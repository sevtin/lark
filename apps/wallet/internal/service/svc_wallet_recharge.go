package service

import (
	"context"
	"errors"

	"gorm.io/gorm"

	"lark/domain/po"
	"lark/domain/repo"
	"lark/pkg/common/xmysql"
	"lark/pkg/common/xsnowflake"
	"lark/pkg/constant"
	pb "lark/pkg/proto/pb_wallet"
	"lark/pkg/walletledger"
)

func (s *walletService) rechargePrior(ctx context.Context, uid uint64, key string, hash string) (*pb.RechargeResp, error) {
	row, err := s.d.Orders.ByRequest(ctx, uid, key)
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, storageFailure("query recharge request", err)
	}
	if row.RequestHash != hash {
		return &pb.RechargeResp{Code: constant.WalletResultConflict, Msg: "原请求键已用于不同充值参数"}, nil
	}
	return &pb.RechargeResp{Data: &pb.MutationData{RequestState: constant.WalletRequestCommitted, BizId: row.OrderId, Status: row.Status, Amount: row.PayableAmount}}, nil
}

func (s *walletService) Recharge(ctx context.Context, req *pb.RechargeReq) (*pb.RechargeResp, error) {
	resp := new(pb.RechargeResp)
	if req.GetUid() <= 0 || !walletledger.ValidRequestID(req.GetRequestId()) || req.Amount == 0 || req.Amount > rechargeMaximum {
		resp.Code = constant.WalletResultInvalid
		resp.Msg = "充值金额应为0.01至10000元，请使用规范UUID"
		return resp, nil
	}
	hash, err := amountHash(req.Amount)
	if err != nil {
		return nil, storageFailure("hash recharge request", err)
	}
	if prior, err := s.rechargePrior(ctx, uint64(req.Uid), req.RequestId, hash); err != nil || prior != nil {
		return prior, err
	}
	if !s.d.Config.Simulated {
		resp.Code = constant.WalletResultUnavailable
		resp.Msg = "测试模拟充值未启用"
		return resp, nil
	}
	owner, err := s.d.Wallets.ByOwner(ctx, uint64(req.Uid), constant.WalletCurrency)
	if errors.Is(err, gorm.ErrRecordNotFound) {
		resp.Code = constant.WalletResultNotInitialized
		resp.Msg = "钱包未初始化"
		return resp, nil
	}
	if err != nil {
		return nil, storageFailure("find recharge wallet", err)
	}
	orderID, paymentID := uint64(xsnowflake.NewSnowflakeID()), uint64(xsnowflake.NewSnowflakeID())
	tx, err := xmysql.BeginTx(ctx, s.d.DB)
	if err != nil {
		return nil, storageFailure("begin simulated recharge", err)
	}
	defer xmysql.Rollback(tx)
	if err := s.d.Orders.CreateTx(ctx, tx, &po.WalletOrder{
		OrderID:       orderID,
		UID:           uint64(req.Uid),
		RequestID:     req.RequestId,
		RequestHash:   hash,
		OrderType:     constant.WalletOrderRecharge,
		WalletID:      owner.WalletId,
		Currency:      constant.WalletCurrency,
		TotalAmount:   req.Amount,
		PayableAmount: req.Amount,
		Subject:       "测试钱包充值",
	}); err != nil {
		if errors.Is(err, repo.ErrWalletRequestConflict) {
			if e := xmysql.Rollback(tx); e != nil {
				return nil, storageFailure("rollback repeated recharge", e)
			}
			prior, e := s.rechargePrior(ctx, uint64(req.Uid), req.RequestId, hash)
			if prior == nil && e == nil {
				return nil, storageFailure("resolve recharge conflict", err)
			}
			return prior, e
		}
		return nil, storageFailure("create recharge order", err)
	}
	security, err := s.d.Security.LockSharedTx(ctx, tx, uint64(req.Uid))
	if errors.Is(err, gorm.ErrRecordNotFound) {
		resp.Code = constant.WalletResultNotInitialized
		resp.Msg = "支付安全记录未初始化"
		return resp, nil
	}
	if err != nil {
		return nil, storageFailure("check recharge payment setup", err)
	}
	if security.PayPasswordHash == "" && !s.d.Config.Recharge.AllowWithoutPayPassword {
		resp.Code = constant.WalletResultPasswordRequired
		resp.Msg = "请先设置支付密码"
		return resp, nil
	}
	wallet, err := s.d.Wallets.GetTx(ctx, tx, owner.WalletId)
	if err != nil {
		return nil, storageFailure("lock recharge wallet", err)
	}
	if wallet.Uid != uint64(req.Uid) || wallet.AssetType != constant.WalletAssetCurrency || wallet.Currency != constant.WalletCurrency {
		resp.Code = constant.WalletResultForbidden
		resp.Msg = "钱包归属或币种不匹配"
		return resp, nil
	}
	now, err := xmysql.NowMillis(ctx, tx)
	if err != nil {
		return nil, storageFailure("read recharge time", err)
	}
	if err := s.d.Payments.CreateTx(ctx, tx, &po.WalletPayment{
		PaymentID:  paymentID,
		OrderID:    orderID,
		RequestID:  req.RequestId,
		PayChannel: constant.WalletPaymentSimulated,
		MerchantID: "simulated",
		Currency:   constant.WalletCurrency,
		Amount:     req.Amount,
		PaidAmount: req.Amount,
		Status:     constant.WalletPaymentPaid,
		PaidTs:     now,
		CreatedTs:  now,
		UpdatedTs:  now,
	}); err != nil {
		return nil, storageFailure("create simulated payment", err)
	}
	if err := s.d.Ledger.CreditTx(ctx, tx, wallet, req.Amount, constant.WalletBizRecharge, paymentID, now); err != nil {
		if errors.Is(err, walletledger.ErrOverflow) {
			resp.Code = constant.WalletResultOverflow
			resp.Msg = "钱包金额超出上限"
			return resp, nil
		}
		if errors.Is(err, walletledger.ErrWalletRestricted) {
			resp.Code = constant.WalletResultForbidden
			resp.Msg = "钱包状态不允许充值"
			return resp, nil
		}
		return nil, storageFailure("credit simulated recharge", err)
	}
	if err := s.d.Orders.UpdateTx(ctx, tx, orderID, constant.WalletOrderPending, map[string]any{"status": constant.WalletOrderPaid, "paid_payment_id": paymentID, "paid_amount": req.Amount, "paid_ts": now, "created_ts": now, "updated_ts": now}); err != nil {
		return nil, storageFailure("complete recharge order", err)
	}
	if err := s.d.Recorder.BalanceTx(ctx, tx, uint64(xsnowflake.NewSnowflakeID()), constant.WalletEventRecharge, paymentID, uint64(req.Uid), wallet.Ver, now); err != nil {
		return nil, storageFailure("record recharge event", err)
	}
	if err := xmysql.Commit(tx); err != nil {
		return nil, storageFailure("commit simulated recharge; query original request", err)
	}
	resp.Data = &pb.MutationData{RequestState: constant.WalletRequestCommitted, BizId: orderID, Status: constant.WalletOrderPaid, Amount: req.Amount}
	return resp, nil
}
