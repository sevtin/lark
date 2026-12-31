package service

import (
	"context"
	"errors"
	"math"

	"gorm.io/gorm"

	"lark/domain/po"
	"lark/domain/repo"
	"lark/pkg/common/xmysql"
	"lark/pkg/common/xsnowflake"
	"lark/pkg/constant"
	"lark/pkg/paysecurity"
	pb "lark/pkg/proto/pb_wallet"
	"lark/pkg/walletledger"
)

func (s *walletService) withdrawalPrior(ctx context.Context, uid uint64, key string, hash string) (*pb.WithdrawResp, error) {
	row, err := s.d.Withdrawals.ByRequest(ctx, uid, key)
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, storageFailure("query withdrawal request", err)
	}
	if row.RequestHash != hash {
		return &pb.WithdrawResp{Code: constant.WalletResultConflict, Msg: "原请求键已用于不同提现参数"}, nil
	}
	return &pb.WithdrawResp{Data: &pb.MutationData{RequestState: constant.WalletRequestCommitted, BizId: row.WithdrawalId, Status: 1, Amount: row.Amount}}, nil
}

func (s *walletService) Withdraw(ctx context.Context, req *pb.WithdrawReq) (*pb.WithdrawResp, error) {
	resp := new(pb.WithdrawResp)
	if req.GetUid() <= 0 || !walletledger.ValidRequestID(req.GetRequestId()) || req.Amount == 0 || req.Amount > math.MaxInt64 {
		resp.Code = constant.WalletResultInvalid
		resp.Msg = "提现参数无效"
		return resp, nil
	}
	hash, err := amountHash(req.Amount)
	if err != nil {
		return nil, storageFailure("hash withdrawal", err)
	}
	if prior, err := s.withdrawalPrior(ctx, uint64(req.Uid), req.RequestId, hash); err != nil || prior != nil {
		return prior, err
	}
	if !s.d.Config.Simulated {
		resp.Code = constant.WalletResultUnavailable
		resp.Msg = "测试模拟提现未启用"
		return resp, nil
	}
	proof, err := s.d.Passwords.Verify(ctx, uint64(req.Uid), req.PayPassword)
	if err != nil {
		if code, msg, ok := paysecurity.Rejection(err); ok {
			resp.Code, resp.Msg = code, msg
			return resp, nil
		}
		return nil, storageFailure("verify withdrawal password", err)
	}
	owner, err := s.d.Wallets.ByOwner(ctx, uint64(req.Uid), constant.WalletCurrency)
	if errors.Is(err, gorm.ErrRecordNotFound) {
		resp.Code = constant.WalletResultNotInitialized
		resp.Msg = "钱包未初始化"
		return resp, nil
	}
	if err != nil {
		return nil, storageFailure("find withdrawal wallet", err)
	}
	id := uint64(xsnowflake.NewSnowflakeID())
	tx, err := xmysql.BeginTx(ctx, s.d.DB)
	if err != nil {
		return nil, storageFailure("begin withdrawal", err)
	}
	defer xmysql.Rollback(tx)
	if err := s.d.Withdrawals.CreateTx(ctx, tx, &po.WalletWithdrawal{WithdrawalID: id, UID: uint64(req.Uid), WalletID: owner.WalletId, RequestID: req.RequestId, RequestHash: hash, Amount: req.Amount}); err != nil {
		if errors.Is(err, repo.ErrWalletRequestConflict) {
			if e := xmysql.Rollback(tx); e != nil {
				return nil, storageFailure("rollback repeated withdrawal", e)
			}
			prior, e := s.withdrawalPrior(ctx, uint64(req.Uid), req.RequestId, hash)
			if prior == nil && e == nil {
				return nil, storageFailure("resolve withdrawal conflict", err)
			}
			return prior, e
		}
		return nil, storageFailure("create withdrawal", err)
	}
	if err := s.d.Passwords.CheckTx(ctx, tx, proof); err != nil {
		if code, msg, ok := paysecurity.Rejection(err); ok {
			resp.Code, resp.Msg = code, msg
			return resp, nil
		}
		return nil, storageFailure("recheck withdrawal credential", err)
	}
	wallet, err := s.d.Wallets.GetTx(ctx, tx, owner.WalletId)
	if err != nil {
		return nil, storageFailure("lock withdrawal wallet", err)
	}
	if wallet.Uid != uint64(req.Uid) || wallet.Currency != constant.WalletCurrency || wallet.AssetType != constant.WalletAssetCurrency {
		resp.Code = constant.WalletResultForbidden
		resp.Msg = "钱包归属不匹配"
		return resp, nil
	}
	now, err := xmysql.NowMillis(ctx, tx)
	if err != nil {
		return nil, storageFailure("read withdrawal time", err)
	}
	if err := s.d.Ledger.DebitTx(ctx, tx, wallet, req.Amount, constant.WalletBizWithdrawal, id, now); err != nil {
		if errors.Is(err, walletledger.ErrInsufficient) {
			resp.Code = constant.WalletResultInsufficient
			resp.Msg = "可用余额不足"
			return resp, nil
		}
		if errors.Is(err, walletledger.ErrWalletRestricted) {
			resp.Code = constant.WalletResultForbidden
			resp.Msg = "钱包不允许支出"
			return resp, nil
		}
		return nil, storageFailure("debit withdrawal", err)
	}
	if err := s.d.Withdrawals.SetCreatedTx(ctx, tx, id, now); err != nil {
		return nil, storageFailure("record withdrawal time", err)
	}
	if err := s.d.Recorder.BalanceTx(ctx, tx, uint64(xsnowflake.NewSnowflakeID()), constant.WalletEventWithdrawal, id, uint64(req.Uid), wallet.Ver, now); err != nil {
		return nil, storageFailure("record withdrawal event", err)
	}
	if err := xmysql.Commit(tx); err != nil {
		return nil, storageFailure("commit withdrawal; query original request", err)
	}
	resp.Data = &pb.MutationData{RequestState: constant.WalletRequestCommitted, BizId: id, Status: 1, Amount: req.Amount}
	return resp, nil
}
