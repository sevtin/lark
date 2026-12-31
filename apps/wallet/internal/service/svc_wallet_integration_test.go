package service

import (
	"context"
	"errors"
	"google.golang.org/protobuf/proto"
	"gorm.io/gorm"
	"lark/apps/internal/funding"
	"lark/domain/cache"
	"lark/domain/po"
	"lark/pkg/common/xmysql"
	"lark/pkg/walletledger"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"lark/apps/internal/funding/testutil"
	"lark/apps/wallet/internal/config"
	"lark/domain/query"
	"lark/domain/repo"
	"lark/pkg/constant"
	pb "lark/pkg/proto/pb_wallet"
)

func integrationWallet(t *testing.T) (*testutil.Fixture, *walletService) {
	f := testutil.New(t)
	s := NewWalletService(Dependencies{DB: f.DB, Config: &config.Config{Simulated: true}, Wallets: f.Wallets, Security: f.Security, Flows: f.Flows, Outbox: f.Outbox, Ledger: f.Ledger, Passwords: f.Passwords, Auth: f.Auth, Recorder: f.Recorder, Expiry: f.Expiry, Orders: repo.NewWalletOrderRepository(f.DB), Payments: repo.NewWalletPaymentRepository(f.DB), Withdrawals: repo.NewWalletWithdrawalRepository(f.DB), Transfers: repo.NewWalletTransferRepository(f.DB)}).(*walletService)
	f.SeedWallet(t, 10, 10000, "123456")
	f.SeedWallet(t, 20, 0, "")
	return f, s
}

func TestIntegrationRechargeSwitchAndPasswordLock(t *testing.T) {
	f, s := integrationWallet(t)
	ctx := t.Context()
	r, err := s.Recharge(ctx, &pb.RechargeReq{Uid: 20, RequestId: testutil.UUID(1), Amount: 100})
	if err != nil || r.Code != constant.WalletResultPasswordRequired {
		t.Fatalf("closed switch: %v %v", r, err)
	}
	if f.Count(t, "wallet_order") != 0 {
		t.Fatal("rejected recharge left an order")
	}
	s.d.Config.Recharge.AllowWithoutPayPassword = true
	for range 2 {
		r, err = s.Recharge(ctx, &pb.RechargeReq{Uid: 20, RequestId: testutil.UUID(1), Amount: 100})
		if err != nil || r.Code != 0 {
			t.Fatalf("recharge: %v %v", r, err)
		}
	}
	if f.Balance(t, 20) != 100 || f.Count(t, "wallet_flow") != 1 {
		t.Fatal("recharge was not idempotent")
	}
	w, err := s.Withdraw(ctx, &pb.WithdrawReq{Uid: 20, RequestId: testutil.UUID(2), Amount: 1, PayPassword: "123456"})
	if err != nil || w.Code != constant.WalletResultPasswordRequired {
		t.Fatalf("unset withdrawal: %v %v", w, err)
	}
	for i := 0; i < 5; i++ {
		_, err := s.d.Passwords.Verify(ctx, 10, "654321")
		if err == nil {
			t.Fatal("wrong password accepted")
		}
	}
	_, err = s.d.Passwords.Verify(ctx, 10, "123456")
	if err == nil {
		t.Fatal("correct password bypassed lock")
	}
	if f.Balance(t, 10) != 10000 || f.Count(t, "wallet_withdrawal") != 0 {
		t.Fatal("rejected withdrawal changed funds")
	}
}

func TestIntegrationTransferReceiptAndReturnRace(t *testing.T) {
	f, s := integrationWallet(t)
	ctx := t.Context()
	send := &pb.TransferReq{Uid: 10, ConvId: 30, ConvType: 1, Amount: 700, PayPassword: "123456", RequestId: testutil.UUID(3)}
	r, err := s.Transfer(ctx, send)
	if err != nil || r.Code != 0 {
		t.Fatalf("send: %v %v", r, err)
	}
	id := r.Data.BizId
	var workers sync.WaitGroup
	for i := 0; i < 8; i++ {
		workers.Add(1)
		go func(i int) {
			defer workers.Done()
			if i%2 == 0 {
				_, _ = s.ReceiveTransfer(ctx, &pb.ReceiveTransferReq{Uid: 20, TransferId: id})
			} else {
				_, _ = s.ReturnTransfer(ctx, &pb.ReturnTransferReq{Uid: 20, TransferId: id})
			}
		}(i)
	}
	workers.Wait()
	row, err := s.d.Transfers.Get(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	if row.TransferStatus != constant.TransferReceived && row.TransferStatus != constant.TransferReturned {
		t.Fatalf("not settled: %v", row)
	}
	if f.Balance(t, 10)+f.Balance(t, 20) != 10000 || f.Count(t, "wallet_flow") != 2 {
		t.Fatal("receipt/return race did not conserve funds")
	}
	if row.TransferStatus == constant.TransferReturned && row.RefundType != constant.TransferRefundReceiver {
		t.Fatal("active refund source changed")
	}
	r, err = s.Transfer(ctx, send)
	if err != nil || r.Code != 0 || r.Data.BizId != id {
		t.Fatalf("original result lost: %v %v", r, err)
	}
	changed := proto.Clone(send).(*pb.TransferReq)
	changed.Amount++
	r, err = s.Transfer(ctx, changed)
	if err != nil || r.Code != constant.WalletResultConflict {
		t.Fatalf("different payload reused UUID: %v %v", r, err)
	}
	tx, err := xmysql.BeginReadOnlyTx(ctx, f.DB)
	if err != nil {
		t.Fatal(err)
	}
	audit, err := query.ReadWalletAuditTx(ctx, tx)
	if err != nil {
		xmysql.Rollback(tx)
		t.Fatal(err)
	}
	if err := xmysql.Commit(tx); err != nil {
		t.Fatal(err)
	}
	if audit.Obligations != "10000" || audit.InvalidWallets+audit.InvalidEnvelopes+audit.InvalidTransfers+audit.InvalidFlows != 0 {
		t.Fatalf("audit: %+v", audit)
	}
	if f.Count(t, "wallet_outbox") != 2 {
		t.Fatal("duplicate event created")
	}
}

func TestIntegrationDeadlineAndPendingRefundRecovery(t *testing.T) {
	f, s := integrationWallet(t)
	ctx := t.Context()
	r, err := s.Transfer(ctx, &pb.TransferReq{Uid: 10, ConvId: 30, ConvType: 1, Amount: 700, PayPassword: "123456", RequestId: testutil.UUID(4)})
	if err != nil || r.Code != 0 {
		t.Fatalf("send: %v %v", r, err)
	}
	id := r.Data.BizId
	if err := f.DB.Exec("UPDATE wallet_transfer SET expires_ts=1 WHERE transfer_id=?", id).Error; err != nil {
		t.Fatal(err)
	}
	receive, err := s.ReceiveTransfer(ctx, &pb.ReceiveTransferReq{Uid: 20, TransferId: id})
	if err != nil || receive.Code != constant.WalletResultExpired {
		t.Fatalf("late receipt: %v %v", receive, err)
	}
	if err := f.DB.Exec("UPDATE wallet SET status=0 WHERE uid=10").Error; err != nil {
		t.Fatal(err)
	}
	_, err = s.ProcessTransferReturn(ctx, &pb.ProcessTransferReturnReq{TransferId: id})
	if err == nil {
		t.Fatal("disabled wallet refund unexpectedly succeeded")
	}
	row, err := s.d.Transfers.Get(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	if row.TransferStatus != constant.TransferReturning || row.RefundType != constant.TransferRefundExpired {
		t.Fatal("failed refund obligation lost")
	}
	if err := f.DB.Exec("UPDATE wallet SET status=1 WHERE uid=10").Error; err != nil {
		t.Fatal(err)
	}
	if err := f.DB.Exec("UPDATE wallet_transfer SET next_retry_ts=0 WHERE transfer_id=?", id).Error; err != nil {
		t.Fatal(err)
	}
	for range 3 {
		r, err := s.ProcessTransferReturn(ctx, &pb.ProcessTransferReturnReq{TransferId: id})
		if err != nil || r.Data.Outcome != constant.ReturnCompleted {
			t.Fatalf("refund recovery: %v %v", r, err)
		}
	}
	if f.Balance(t, 10) != 10000 || f.Balance(t, 20) != 0 || f.Count(t, "wallet_flow") != 2 {
		t.Fatal("refund recovery duplicated or lost funds")
	}
}

type failedOutbox struct{ repo.WalletOutboxRepository }

func (failedOutbox) CreateTx(context.Context, *gorm.DB, *po.WalletOutbox) error {
	return errors.New("injected outbox failure")
}
func TestIntegrationRollbackAndConcurrentLedgerDebits(t *testing.T) {
	f, s := integrationWallet(t)
	ctx := t.Context()
	s.d.Recorder = funding.NewRecorder(failedOutbox{})
	_, err := s.Recharge(ctx, &pb.RechargeReq{Uid: 10, RequestId: testutil.UUID(8), Amount: 100})
	if err == nil {
		t.Fatal("outbox failure ignored")
	}
	if f.Balance(t, 10) != 10000 || f.Count(t, "wallet_flow") != 0 || f.Count(t, "wallet_order") != 0 || f.Count(t, "wallet_payment") != 0 {
		t.Fatal("outbox failure committed partial funds")
	}
	var workers sync.WaitGroup
	var succeeded atomic.Int64
	for i := 0; i < 20; i++ {
		workers.Add(1)
		go func(i int) {
			defer workers.Done()
			tx, err := xmysql.BeginTx(ctx, f.DB)
			if err != nil {
				t.Error(err)
				return
			}
			defer xmysql.Rollback(tx)
			w, err := f.Wallets.GetTx(ctx, tx, 10)
			if err != nil {
				t.Error(err)
				return
			}
			err = f.Ledger.DebitTx(ctx, tx, w, 1000, constant.WalletBizWithdrawal, uint64(i+1), 1000)
			if errors.Is(err, walletledger.ErrInsufficient) {
				return
			}
			if err != nil {
				t.Error(err)
				return
			}
			if err = xmysql.Commit(tx); err != nil {
				t.Error(err)
				return
			}
			succeeded.Add(1)
		}(i)
	}
	workers.Wait()
	if succeeded.Load() != 10 || f.Balance(t, 10) != 0 || f.Count(t, "wallet_flow") != 10 {
		t.Fatal("concurrent debits violated balance floor or flow count")
	}
}

func TestIntegrationExpiryHintAndBusinessLock(t *testing.T) {
	f, _ := integrationWallet(t)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	ids, _, err := f.Expiry.Watch(ctx, cache.FundingTransfer)
	if err != nil {
		t.Fatal(err)
	}
	_, release, err := f.Expiry.Acquire(ctx, cache.FundingTransfer, 888)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := f.Expiry.Acquire(ctx, cache.FundingTransfer, 888); !errors.Is(err, cache.ErrFundingLockBusy) {
		t.Fatalf("parallel lock accepted: %v", err)
	}
	release()
	now, err := xmysql.NowMillis(ctx, f.DB)
	if err != nil {
		t.Fatal(err)
	}
	if err := f.Expiry.SetDeadline(ctx, cache.FundingTransfer, 888, now+100); err != nil {
		t.Fatal(err)
	}
	select {
	case id := <-ids:
		if id != 888 {
			t.Fatalf("wrong ID %d", id)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("expiry notification not received")
	}
}

func TestIntegrationTransferReturnAttemptFencesLateWorker(t *testing.T) {
	f, s := integrationWallet(t)
	ctx := t.Context()
	r, err := s.Transfer(ctx, &pb.TransferReq{Uid: 10, ConvId: 30, ConvType: 1, Amount: 700, PayPassword: "123456", RequestId: testutil.UUID(60)})
	if err != nil || r.Code != 0 {
		t.Fatalf("send: %v %v", r, err)
	}
	id := r.Data.BizId
	if err := f.DB.Exec("UPDATE wallet_transfer SET expires_ts=1 WHERE transfer_id=?", id).Error; err != nil {
		t.Fatal(err)
	}
	old, accepted, err := s.acceptTransferReturn(ctx, id, 0, false)
	if err != nil || !accepted {
		t.Fatalf("accept: %v %v", accepted, err)
	}
	if _, accepted, err := s.acceptTransferReturn(ctx, id, 0, false); err != nil || accepted {
		t.Fatalf("in-flight attempt admitted twice: %v %v", accepted, err)
	}
	time.Sleep(funding.ReturnAttemptLease + 50*time.Millisecond)
	current, accepted, err := s.acceptTransferReturn(ctx, id, 0, false)
	if err != nil || !accepted {
		t.Fatalf("retry: %v %v", accepted, err)
	}
	original, err := s.original(ctx, constant.WalletEventTransferPay, id)
	if err != nil {
		t.Fatal(err)
	}
	stale, err := s.settleTransferReturn(ctx, old, original)
	if err != nil || stale.TransferStatus != constant.TransferReturning || f.Balance(t, 10) != 9300 {
		t.Fatalf("late settlement bypassed attempt fence: %v %v", stale, err)
	}
	s.scheduleTransferRetry(ctx, old)
	row, err := s.d.Transfers.Get(ctx, id)
	if err != nil || row.RetryCount != current.RetryCount || row.NextRetryTs != current.NextRetryTs {
		t.Fatalf("late worker changed new attempt: %v %v", row, err)
	}
	posted, err := s.settleTransferReturn(ctx, current, original)
	if err != nil || posted.TransferStatus != constant.TransferReturned || f.Balance(t, 10) != 10000 || f.Count(t, "wallet_flow") != 2 || f.Count(t, "wallet_outbox") != 2 {
		t.Fatalf("current attempt failed to settle once: %v %v", posted, err)
	}
}

func TestIntegrationAuditIncludesExpiredUnacceptedReturns(t *testing.T) {
	for _, active := range []bool{false, true} {
		name := "expired"
		if active {
			name = "receiver_return"
		}
		t.Run(name, func(t *testing.T) {
			f, s := integrationWallet(t)
			ctx := t.Context()
			r, err := s.Transfer(ctx, &pb.TransferReq{Uid: 10, ConvId: 30, ConvType: 1, Amount: 700, PayPassword: "123456", RequestId: testutil.UUID(61)})
			if err != nil || r.Code != 0 {
				t.Fatalf("send: %v %v", r, err)
			}
			id := r.Data.BizId
			read := func() *query.WalletAudit {
				tx, err := xmysql.BeginReadOnlyTx(ctx, f.DB)
				if err != nil {
					t.Fatal(err)
				}
				defer xmysql.Rollback(tx)
				audit, err := query.ReadWalletAuditTx(ctx, tx)
				if err != nil {
					t.Fatal(err)
				}
				return audit
			}
			audit := read()
			if audit.PendingReturns != 0 || audit.OldestReturnTs != 0 {
				t.Fatalf("unexpired transfer counted as pending: %+v", audit)
			}
			if !active {
				if err := f.DB.Exec("UPDATE wallet_transfer SET expires_ts=1 WHERE transfer_id=?", id).Error; err != nil {
					t.Fatal(err)
				}
				audit = read()
				if audit.PendingReturns != 1 || audit.OldestReturnTs != 1 {
					t.Fatalf("expired obligation omitted: %+v", audit)
				}
			}
			accepted, process, err := s.acceptTransferReturn(ctx, id, 20, active)
			if err != nil || !process {
				t.Fatalf("accept return: %v %v", process, err)
			}
			due := uint64(1)
			if active {
				due = accepted.RefundRequestedTs
			}
			audit = read()
			if audit.PendingReturns != 1 || audit.OldestReturnTs != due {
				t.Fatalf("wrong return obligation age: %+v, due=%d", audit, due)
			}
		})
	}
}

func TestIntegrationGroupTransferRequiresSelectedMember(t *testing.T) {
	f, s := integrationWallet(t)
	ctx := t.Context()
	req := &pb.TransferReq{Uid: 10, ConvId: 40, ConvType: 2, ReceiverUid: 20, RequestId: testutil.UUID(80), Amount: 200, PayPassword: "123456"}
	sent, err := s.Transfer(ctx, req)
	if err != nil || sent.Code != 0 {
		t.Fatalf("group transfer: %v %v", sent, err)
	}
	denied, err := s.ReceiveTransfer(ctx, &pb.ReceiveTransferReq{Uid: 10, TransferId: sent.Data.BizId})
	if err != nil || denied.Code != constant.WalletResultForbidden {
		t.Fatal("payer received directed transfer")
	}
	received, err := s.ReceiveTransfer(ctx, &pb.ReceiveTransferReq{Uid: 20, TransferId: sent.Data.BizId})
	if err != nil || received.Code != 0 {
		t.Fatalf("group receipt: %v %v", received, err)
	}
	if f.Balance(t, 10) != 9800 || f.Balance(t, 20) != 200 {
		t.Fatal("group transfer balances")
	}
}
