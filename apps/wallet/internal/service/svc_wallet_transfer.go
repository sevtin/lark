package service

import (
	"context"
	"errors"
	"log/slog"
	"math"

	"gorm.io/gorm"

	"lark/apps/internal/funding"
	"lark/domain/cache"
	"lark/domain/po"
	"lark/domain/repo"
	"lark/pkg/common/xmysql"
	"lark/pkg/common/xsnowflake"
	"lark/pkg/constant"
	"lark/pkg/fundingwire"
	"lark/pkg/paysecurity"
	dto "lark/pkg/proto/dto_wallet"
	msg "lark/pkg/proto/pb_msg"
	pb "lark/pkg/proto/pb_wallet"
	"lark/pkg/walletledger"
)

func (s *walletService) transferPrior(ctx context.Context, uid uint64, key string, hash string) (*pb.TransferResp, error) {
	row, err := s.d.Transfers.ByRequest(ctx, uid, key)
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, storageFailure("query transfer request", err)
	}
	if row.RequestHash != hash {
		return &pb.TransferResp{Code: constant.WalletResultConflict, Msg: "原请求键已用于不同转账参数"}, nil
	}
	return &pb.TransferResp{Data: transferResult(row)}, nil
}

func (s *walletService) Transfer(ctx context.Context, req *pb.TransferReq) (*pb.TransferResp, error) {
	resp := new(pb.TransferResp)
	if req.GetUid() <= 0 || !walletledger.ValidRequestID(req.GetRequestId()) || req.Amount == 0 || req.Amount > math.MaxInt64 {
		resp.Code = constant.WalletResultInvalid
		resp.Msg = "转账参数无效，不支持向本人转账"
		return resp, nil
	}
	if req.ConvType == constant.ConversationTypeGroup && req.ReceiverUid == 0 {
		resp.Code, resp.Msg = constant.WalletResultInvalid, "请选择群内收款人"
		return resp, nil
	}
	hash, err := transferHash(req)
	if err != nil {
		return nil, storageFailure("hash transfer request", err)
	}
	if prior, err := s.transferPrior(ctx, uint64(req.Uid), req.RequestId, hash); err != nil || prior != nil {
		return prior, err
	}
	if !s.d.Config.Simulated {
		resp.Code, resp.Msg = constant.WalletResultUnavailable, "当前资金测试模式未启用"
		return resp, nil
	}
	proof, err := s.d.Passwords.Verify(ctx, uint64(req.Uid), req.PayPassword)
	if err != nil {
		if code, message, ok := paysecurity.Rejection(err); ok {
			resp.Code, resp.Msg = code, message
			return resp, nil
		}
		return nil, storageFailure("verify transfer payment password", err)
	}
	snapshot, err := s.d.Auth.Prepare(ctx, req.Uid, req.ConvId, req.ConvType, req.ReceiverUid)
	if errors.Is(err, funding.ErrScopeDisabled) {
		resp.Code = constant.WalletResultUnavailable
		resp.Msg = "仅支持私聊和群聊转账"
		return resp, nil
	}
	if errors.Is(err, funding.ErrPermission) {
		resp.Code = constant.WalletResultForbidden
		resp.Msg = "当前会话不允许转账"
		return resp, nil
	}
	if err != nil {
		return nil, storageFailure("authorize transfer", err)
	}
	owner, err := s.d.Wallets.ByOwner(ctx, uint64(req.Uid), constant.WalletCurrency)
	if errors.Is(err, gorm.ErrRecordNotFound) {
		resp.Code = constant.WalletResultNotInitialized
		resp.Msg = "钱包未初始化"
		return resp, nil
	}
	if err != nil {
		return nil, storageFailure("find transfer wallet", err)
	}
	id := uint64(xsnowflake.NewSnowflakeID())
	tx, err := xmysql.BeginTx(ctx, s.d.DB)
	if err != nil {
		return nil, storageFailure("begin transfer", err)
	}
	defer xmysql.Rollback(tx)
	row := &po.WalletTransfer{
		TransferID:     id,
		SenderUID:      uint64(req.Uid),
		ReceiverUID:    snapshot.ReceiverUID,
		SenderWalletID: owner.WalletId,
		RequestID:      req.RequestId,
		RequestHash:    hash,
		ConvID:         req.ConvId,
		Amount:         req.Amount,
		Remark:         req.Remark,
		TransferStatus: constant.TransferWaiting,
	}
	if err := s.d.Transfers.CreateTx(ctx, tx, row); err != nil {
		if errors.Is(err, repo.ErrWalletRequestConflict) {
			if e := xmysql.Rollback(tx); e != nil {
				return nil, storageFailure("rollback repeated transfer", e)
			}
			prior, e := s.transferPrior(ctx, uint64(req.Uid), req.RequestId, hash)
			if prior == nil && e == nil {
				return nil, storageFailure("resolve transfer conflict", err)
			}
			return prior, e
		}
		return nil, storageFailure("create funded transfer", err)
	}
	if err := s.d.Passwords.CheckTx(ctx, tx, proof); err != nil {
		if code, message, ok := paysecurity.Rejection(err); ok {
			resp.Code, resp.Msg = code, message
			return resp, nil
		}
		return nil, storageFailure("recheck transfer credential", err)
	}
	wallet, err := s.d.Wallets.GetTx(ctx, tx, owner.WalletId)
	if err != nil {
		return nil, storageFailure("lock transfer wallet", err)
	}
	if wallet.Uid != uint64(req.Uid) || wallet.Currency != constant.WalletCurrency || wallet.AssetType != constant.WalletAssetCurrency {
		resp.Code = constant.WalletResultForbidden
		resp.Msg = "出资钱包归属不匹配"
		return resp, nil
	}
	now, err := xmysql.NowMillis(ctx, tx)
	if err != nil {
		return nil, storageFailure("read transfer time", err)
	}
	expires := now + uint64(fundingValidity.Milliseconds())
	if err := s.d.Ledger.DebitTx(ctx, tx, wallet, req.Amount, constant.WalletBizTransferPay, id, now); err != nil {
		if errors.Is(err, walletledger.ErrInsufficient) {
			resp.Code = constant.WalletResultInsufficient
			resp.Msg = "可用余额不足"
			return resp, nil
		}
		if errors.Is(err, walletledger.ErrWalletRestricted) {
			resp.Code = constant.WalletResultForbidden
			resp.Msg = "钱包不允许转账支出"
			return resp, nil
		}
		return nil, storageFailure("debit transfer", err)
	}
	if err := s.d.Transfers.UpdateTx(ctx, tx, id, constant.TransferWaiting, map[string]any{"created_ts": now, "updated_ts": now, "expires_ts": expires}); err != nil {
		return nil, storageFailure("record transfer deadline", err)
	}
	eventID := uint64(xsnowflake.NewSnowflakeID())
	body := &msg.TransferMsg{
		EventId:     eventID,
		TransferId:  id,
		SenderUid:   uint64(req.Uid),
		ReceiverUid: snapshot.ReceiverUID,
		AssetType:   msg.WalletAssetType(constant.WalletAssetCurrency),
		Currency:    constant.WalletCurrency,
		Amount:      req.Amount,
		Remark:      req.Remark,
		CreatedTs:   now,
		ExpiresTs:   expires,
	}
	frame, err := fundingwire.New(eventID, id, snapshot.Epoch, snapshot.Conversation(), body)
	if err != nil {
		return nil, storageFailure("construct trusted transfer card", err)
	}
	if err := s.d.Recorder.MessageTx(ctx, tx, frame, now); err != nil {
		return nil, storageFailure("record transfer event", err)
	}
	if err := xmysql.Commit(tx); err != nil {
		return nil, storageFailure("commit transfer; query original request", err)
	}
	if err := s.d.Expiry.SetDeadline(ctx, cache.FundingTransfer, id, expires); err != nil {
		slog.Warn("transfer expiry hint requires scan compensation", "transfer_id", id, "error", err)
	}
	resp.Data = transferResult(&dto.WalletTransferState{
		TransferId:     id,
		SenderUid:      uint64(req.Uid),
		ReceiverUid:    snapshot.ReceiverUID,
		ConvId:         req.ConvId,
		Amount:         req.Amount,
		Remark:         req.Remark,
		TransferStatus: constant.TransferWaiting,
		CreatedTs:      now,
		ExpiresTs:      expires,
	})
	return resp, nil
}
