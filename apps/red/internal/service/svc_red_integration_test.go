package service

import (
	"fmt"
	"lark/apps/internal/funding"
	"lark/apps/internal/funding/testutil"
	"lark/apps/red/internal/config"
	"lark/domain/cache"
	"lark/domain/repo"
	"lark/pkg/constant"
	pb "lark/pkg/proto/pb_red"
	"sync"
	"testing"
	"time"
)

func integrationRed(t *testing.T) (*testutil.Fixture, *redService) {
	f := testutil.New(t)
	s := NewRedService(Dependencies{Groups: f.Groups, DB: f.DB, Config: &config.Config{Simulated: true}, Wallets: f.Wallets, Outbox: f.Outbox, Ledger: f.Ledger, Passwords: f.Passwords, Auth: f.Auth, Recorder: f.Recorder, Expiry: f.Expiry, Cache: cache.NewEnvelopeClaims(f.Redis), Envelopes: repo.NewRedEnvelopeRepository(f.DB), Shares: repo.NewRedEnvelopeShareRepository(f.DB), Receivers: repo.NewRedEnvelopeReceiverRepository(f.DB), Claims: repo.NewRedEnvelopeClaimRepository(f.DB)}).(*redService)
	f.SeedWallet(t, 10, 10000, "123456")
	f.SeedWallet(t, 20, 0, "")
	return f, s
}
func sendEnvelope(t *testing.T, s *redService, key int) uint64 {
	t.Helper()
	r, err := s.Send(t.Context(), &pb.SendReq{Uid: 10, ConvId: 30, ConvType: 1, RequestId: testutil.UUID(key), Amount: 500, PayPassword: "123456", EnvelopeType: 1, ReceiverType: 1, TotalCount: 1})
	if err != nil || r.Code != 0 {
		t.Fatalf("send envelope: %v %v", r, err)
	}
	return r.Data.EnvelopeId
}
func TestIntegrationEnvelopeConcurrentClaimAfterCacheLoss(t *testing.T) {
	f, s := integrationRed(t)
	id := sendEnvelope(t, s, 1)
	ctx := t.Context()
	keys, err := f.Redis.Raw().Keys(ctx, f.Redis.RealKey("red:*")).Result()
	if err != nil {
		t.Fatal(err)
	}
	if len(keys) > 0 {
		if err := f.Redis.Raw().Del(ctx, keys...).Err(); err != nil {
			t.Fatal(err)
		}
	}
	var group sync.WaitGroup
	for range 8 {
		group.Add(1)
		go func() { defer group.Done(); _, _ = s.Claim(ctx, &pb.ClaimReq{Uid: 20, EnvelopeId: id}) }()
	}
	group.Wait()
	r, err := s.Claim(ctx, &pb.ClaimReq{Uid: 20, EnvelopeId: id})
	if err != nil || r.Code != 0 || r.Data.Amount != 500 {
		t.Fatalf("claim: %v %v", r, err)
	}
	if f.Balance(t, 10) != 9500 || f.Balance(t, 20) != 500 || f.Count(t, "red_envelope_claim") != 1 || f.Count(t, "wallet_flow") != 2 {
		t.Fatal("concurrent claim violated conservation or uniqueness")
	}
	detail, err := s.Detail(ctx, &pb.DetailReq{Uid: 20, EnvelopeId: id})
	if err != nil || detail.Code != 0 || detail.Data.Envelope.Status != constant.EnvelopeClaimed || detail.Data.MyClaim == nil || len(detail.Data.Claims) != 1 {
		t.Fatalf("inconsistent detail: %v %v", detail, err)
	}
	denied, err := s.Detail(ctx, &pb.DetailReq{Uid: 30, EnvelopeId: id})
	if err != nil || denied.Code != constant.WalletResultForbidden {
		t.Fatal("detail leaked")
	}
}
func TestIntegrationEnvelopeExpiryAndRefundRecovery(t *testing.T) {
	f, s := integrationRed(t)
	id := sendEnvelope(t, s, 2)
	ctx := t.Context()
	if err := f.DB.Exec("UPDATE red_envelope SET expires_ts=1 WHERE envelope_id=?", id).Error; err != nil {
		t.Fatal(err)
	}
	r, err := s.Claim(ctx, &pb.ClaimReq{Uid: 20, EnvelopeId: id})
	if err != nil || r.Code != constant.WalletResultExpired {
		t.Fatalf("expired claim: %v %v", r, err)
	}
	if err := f.DB.Exec("UPDATE wallet SET status=0 WHERE uid=10").Error; err != nil {
		t.Fatal(err)
	}
	if _, err := s.ProcessEnvelopeReturn(ctx, &pb.ProcessEnvelopeReturnReq{EnvelopeId: id}); err == nil {
		t.Fatal("disabled wallet accepted refund")
	}
	row, err := s.d.Envelopes.Get(ctx, id)
	if err != nil || row.Status != constant.EnvelopeReturning || row.RemainingAmount != 500 {
		t.Fatalf("refund obligation lost: %v %v", row, err)
	}
	if err := f.DB.Exec("UPDATE wallet SET status=1 WHERE uid=10").Error; err != nil {
		t.Fatal(err)
	}
	if err := f.DB.Exec("UPDATE red_envelope SET next_retry_ts=0 WHERE envelope_id=?", id).Error; err != nil {
		t.Fatal(err)
	}
	for range 2 {
		r, err := s.ProcessEnvelopeReturn(ctx, &pb.ProcessEnvelopeReturnReq{EnvelopeId: id})
		if err != nil || r.Data.Outcome != constant.ReturnCompleted {
			t.Fatalf("refund: %v %v", r, err)
		}
	}
	if f.Balance(t, 10) != 10000 || f.Balance(t, 20) != 0 || f.Count(t, "wallet_flow") != 2 {
		t.Fatal("refund duplicated money")
	}
	row, err = s.d.Envelopes.Get(ctx, id)
	if err != nil || row.RemainingAmount != 0 || row.RefundedAmount != 500 || row.RefundedCount != 1 {
		t.Fatalf("refund snapshot: %v %v", row, err)
	}
}

func TestIntegrationCorruptCandidateRebuildsFromImmutableShare(t *testing.T) {
	f, s := integrationRed(t)
	id := sendEnvelope(t, s, 3)
	ctx := t.Context()
	keys, err := f.Redis.Raw().Keys(ctx, f.Redis.RealKey("red:*:shares")).Result()
	if err != nil || len(keys) != 1 {
		t.Fatalf("share key: %v %v", keys, err)
	}
	if err := f.Redis.Raw().LSet(ctx, keys[0], 0, "1:499").Err(); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Claim(ctx, &pb.ClaimReq{Uid: 20, EnvelopeId: id}); err == nil {
		t.Fatal("corrupt candidate was accepted")
	}
	if f.Balance(t, 20) != 0 || f.Count(t, "red_envelope_claim") != 0 {
		t.Fatal("corrupt candidate changed funds")
	}
	result, err := s.Claim(ctx, &pb.ClaimReq{Uid: 20, EnvelopeId: id})
	if err != nil || result.Code != 0 || result.Data.Amount != 500 {
		t.Fatalf("candidate did not recover: %v %v", result, err)
	}
	if f.Balance(t, 10)+f.Balance(t, 20) != 10000 {
		t.Fatal("candidate recovery changed total funds")
	}
}

func TestIntegrationEnvelopeCorruptCacheRecovers(t *testing.T) {
	for _, broken := range []string{"state", "deadlines", "malformed"} {
		t.Run(broken, func(t *testing.T) {
			f, s := integrationRed(t)
			id := sendEnvelope(t, s, 50)
			ctx := t.Context()
			base := fmt.Sprintf("red:{envelope:%d}", id)
			state := f.Redis.RealKey(base + ":state")
			gen := f.Redis.Raw().HGet(ctx, state, "generation").Val()
			var err error
			switch broken {
			case "state":
				err = f.Redis.Raw().Set(ctx, state, "wrong-type", 0).Err()
			case "deadlines":
				err = f.Redis.Raw().Set(ctx, f.Redis.RealKey(base+":"+gen+":reservation_deadlines"), "wrong-type", 0).Err()
			case "malformed":
				err = f.Redis.Raw().LSet(ctx, f.Redis.RealKey(base+":"+gen+":shares"), 0, "broken").Err()
			}
			if err != nil {
				t.Fatal(err)
			}
			result, err := s.Claim(ctx, &pb.ClaimReq{Uid: 20, EnvelopeId: id})
			if err != nil || result.Code != 0 || result.GetData().GetAmount() != 500 {
				t.Fatalf("claim failed to rebuild: %v %v", result, err)
			}
			if f.Balance(t, 10) != 9500 || f.Balance(t, 20) != 500 || f.Count(t, "wallet_flow") != 2 || f.Count(t, "red_envelope_claim") != 1 || f.Count(t, "wallet_outbox") != 2 {
				t.Fatal("cache recovery violated settlement uniqueness")
			}
		})
	}
}

func TestIntegrationEnvelopeReturnAttemptFencesLateWorker(t *testing.T) {
	f, s := integrationRed(t)
	ctx := t.Context()
	id := sendEnvelope(t, s, 60)
	if err := f.DB.Exec("UPDATE red_envelope SET expires_ts=1 WHERE envelope_id=?", id).Error; err != nil {
		t.Fatal(err)
	}
	old, accepted, err := s.acceptEnvelopeReturn(ctx, id)
	if err != nil || !accepted {
		t.Fatalf("accept: %v %v", accepted, err)
	}
	if _, accepted, err := s.acceptEnvelopeReturn(ctx, id); err != nil || accepted {
		t.Fatalf("in-flight attempt admitted twice: %v %v", accepted, err)
	}
	time.Sleep(funding.ReturnAttemptLease + 50*time.Millisecond)
	current, accepted, err := s.acceptEnvelopeReturn(ctx, id)
	if err != nil || !accepted {
		t.Fatalf("retry: %v %v", accepted, err)
	}
	original, err := s.original(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	stale, err := s.settleEnvelopeReturn(ctx, old, original)
	if err != nil || stale.Status != constant.EnvelopeReturning || f.Balance(t, 10) != 9500 {
		t.Fatalf("late settlement bypassed attempt fence: %v %v", stale, err)
	}
	s.scheduleEnvelopeRetry(ctx, old)
	row, err := s.d.Envelopes.Get(ctx, id)
	if err != nil || row.RetryCount != current.RetryCount || row.NextRetryTs != current.NextRetryTs {
		t.Fatalf("late worker changed new attempt: %v %v", row, err)
	}
	posted, err := s.settleEnvelopeReturn(ctx, current, original)
	if err != nil || posted.Status != constant.EnvelopeReturned || f.Balance(t, 10) != 10000 || f.Count(t, "wallet_flow") != 2 || f.Count(t, "wallet_outbox") != 2 {
		t.Fatalf("current attempt failed to settle once: %v %v", posted, err)
	}
}

func TestIntegrationGroupEnvelopeClaimsAndRemainingRefund(t *testing.T) {
	f, s := integrationRed(t)
	ctx := t.Context()
	sent, err := s.Send(ctx, &pb.SendReq{Uid: 10, ConvId: 40, ConvType: 2, RequestId: testutil.UUID(80), Amount: 300, PayPassword: "123456", EnvelopeType: 1, ReceiverType: 2, TotalCount: 3})
	if err != nil || sent.Code != 0 {
		t.Fatalf("group envelope: %v %v", sent, err)
	}
	id := sent.Data.EnvelopeId
	own, err := s.Claim(ctx, &pb.ClaimReq{Uid: 10, EnvelopeId: id})
	if err != nil || own.Code != 0 || own.Data.Amount != 100 {
		t.Fatalf("sender claim: %v %v", own, err)
	}
	peer, err := s.Claim(ctx, &pb.ClaimReq{Uid: 20, EnvelopeId: id})
	if err != nil || peer.Code != 0 || peer.Data.Amount != 100 {
		t.Fatalf("member claim: %v %v", peer, err)
	}
	outsider, err := s.Claim(ctx, &pb.ClaimReq{Uid: 40, EnvelopeId: id})
	if err != nil || outsider.Code != constant.WalletResultForbidden {
		t.Fatalf("outsider: %v %v", outsider, err)
	}
	if f.Count(t, "red_envelope_receiver") != 0 {
		t.Fatal("group packet copied all members")
	}
	// 时钟推进到有效期之后，验证正常到期时只退未领取的剩余一份。
	if err := f.DB.Exec("UPDATE red_envelope SET expires_ts=1 WHERE envelope_id=?", id).Error; err != nil {
		t.Fatal(err)
	}
	returned, err := s.ProcessEnvelopeReturn(ctx, &pb.ProcessEnvelopeReturnReq{EnvelopeId: id})
	if err != nil || returned.Data.Outcome != constant.ReturnCompleted {
		t.Fatalf("remaining refund: %v %v", returned, err)
	}
	if f.Balance(t, 10) != 9900 || f.Balance(t, 20) != 100 || f.Count(t, "wallet_flow") != 4 {
		t.Fatal("group packet lost conservation")
	}
}

func TestIntegrationGroupExclusiveEnvelopeOnlySelectedMember(t *testing.T) {
	f, s := integrationRed(t)
	ctx := t.Context()
	sent, err := s.Send(ctx, &pb.SendReq{Uid: 10, ConvId: 40, ConvType: 2, RequestId: testutil.UUID(81), Amount: 123, PayPassword: "123456", EnvelopeType: 1, ReceiverType: constant.EnvelopeGroupSelected, ReceiverUids: []uint64{20}, TotalCount: 1})
	if err != nil || sent.Code != 0 {
		t.Fatalf("exclusive send: %v %v", sent, err)
	}
	id := sent.Data.EnvelopeId
	for _, uid := range []int64{10, 30} {
		claim, err := s.Claim(ctx, &pb.ClaimReq{Uid: uid, EnvelopeId: id})
		if err != nil || claim.Code != constant.WalletResultForbidden {
			t.Fatalf("non-target %d claim: %v %v", uid, claim, err)
		}
	}
	detail, err := s.Detail(ctx, &pb.DetailReq{Uid: 20, EnvelopeId: id})
	if err != nil || detail.Code != 0 || !detail.Data.CanClaim {
		t.Fatalf("target detail: %v %v", detail, err)
	}
	own, err := s.Detail(ctx, &pb.DetailReq{Uid: 10, EnvelopeId: id})
	if err != nil || own.Code != 0 || own.Data.CanClaim {
		t.Fatalf("sender detail: %v %v", own, err)
	}
	claim, err := s.Claim(ctx, &pb.ClaimReq{Uid: 20, EnvelopeId: id})
	if err != nil || claim.Code != 0 || claim.Data.Amount != 123 {
		t.Fatalf("target claim: %v %v", claim, err)
	}
	again, err := s.Claim(ctx, &pb.ClaimReq{Uid: 20, EnvelopeId: id})
	if err != nil || again.Data.ClaimId != claim.Data.ClaimId {
		t.Fatalf("duplicate claim: %v %v", again, err)
	}
	if f.Balance(t, 10) != 9877 || f.Balance(t, 20) != 123 || f.Count(t, "red_envelope_receiver") != 1 || f.Count(t, "wallet_flow") != 2 {
		t.Fatal("exclusive settlement mismatch")
	}
}
