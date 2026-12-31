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
	msg "lark/pkg/proto/pb_msg"
	pb "lark/pkg/proto/pb_red"
	"lark/pkg/walletledger"
)

func (s *redService) sendPrior(ctx context.Context, uid uint64, key string, hash string) (*pb.SendResp, error) {
	row, err := s.d.Envelopes.ByRequest(ctx, uid, key)
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, storageFailure("query envelope request", err)
	}
	if row.RequestHash != hash {
		return &pb.SendResp{Code: constant.WalletResultConflict, Msg: "原请求键已用于不同红包参数"}, nil
	}
	return &pb.SendResp{Data: &pb.SendData{RequestState: constant.WalletRequestCommitted, EnvelopeId: row.EnvelopeId, ExpiresTs: row.ExpiresTs, Status: row.Status}}, nil
}

func (s *redService) Send(ctx context.Context, req *pb.SendReq) (*pb.SendResp, error) {
	resp := new(pb.SendResp)
	if req.GetUid() <= 0 || !walletledger.ValidRequestID(req.RequestId) || req.Amount == 0 || req.Amount > math.MaxInt64 || (req.EnvelopeType != constant.EnvelopeEqual && req.EnvelopeType != constant.EnvelopeRandom) {
		resp.Code = constant.WalletResultInvalid
		resp.Msg = "红包业务参数无效"
		return resp, nil
	}
	hash, err := sendHash(req)
	if err != nil {
		return nil, storageFailure("hash envelope request", err)
	}
	if prior, err := s.sendPrior(ctx, uint64(req.Uid), req.RequestId, hash); err != nil || prior != nil {
		return prior, err
	}
	private := req.ConvType == constant.ConversationTypePrivate
	group := req.ConvType == constant.ConversationTypeGroup
	exclusive := group && req.ReceiverType == constant.EnvelopeGroupSelected
	targetsValid := len(req.ReceiverUids) == 0
	var target uint64
	if exclusive {
		targetsValid = len(req.ReceiverUids) == 1 && req.ReceiverUids[0] != 0 && req.TotalCount == 1
		if targetsValid {
			target = req.ReceiverUids[0]
		}
	}
	if !targetsValid ||
		req.TotalCount == 0 || req.TotalCount > constant.EnvelopeMaximumShares ||
		req.Amount < uint64(req.TotalCount) ||
		(req.EnvelopeType == constant.EnvelopeEqual && req.Amount%uint64(req.TotalCount) != 0) ||
		(!private && !group) ||
		(private && (req.ReceiverType != constant.EnvelopePrivate || req.TotalCount != 1)) ||
		(group && req.ReceiverType != constant.EnvelopeGroupAll && !exclusive) {
		resp.Code, resp.Msg = constant.WalletResultInvalid, "红包范围、份数或金额无效；专属红包须指定一名成员"
		return resp, nil
	}
	if !s.d.Config.Simulated {
		resp.Code = constant.WalletResultUnavailable
		resp.Msg = "当前资金测试模式未启用"
		return resp, nil
	}
	proof, err := s.d.Passwords.Verify(ctx, uint64(req.Uid), req.PayPassword)
	if err != nil {
		if code, message, ok := paysecurity.Rejection(err); ok {
			resp.Code, resp.Msg = code, message
			return resp, nil
		}
		return nil, storageFailure("verify envelope payment password", err)
	}
	snapshot, err := s.d.Auth.Prepare(ctx, req.Uid, req.ConvId, req.ConvType, target)
	if errors.Is(err, funding.ErrPermission) {
		resp.Code = constant.WalletResultForbidden
		resp.Msg = "当前会话不允许发红包"
		return resp, nil
	}
	if err != nil {
		return nil, storageFailure("authorize envelope payment", err)
	}
	owner, err := s.d.Wallets.ByOwner(ctx, uint64(req.Uid), constant.WalletCurrency)
	if errors.Is(err, gorm.ErrRecordNotFound) {
		resp.Code = constant.WalletResultNotInitialized
		resp.Msg = "钱包未初始化"
		return resp, nil
	}
	if err != nil {
		return nil, storageFailure("find envelope wallet", err)
	}
	id := uint64(xsnowflake.NewSnowflakeID())
	shares, err := allocateShares(id, req.Amount, req.TotalCount, req.EnvelopeType, s.random)
	if err != nil {
		return nil, storageFailure("allocate envelope shares", err)
	}
	tx, err := xmysql.BeginTx(ctx, s.d.DB)
	if err != nil {
		return nil, storageFailure("begin envelope payment", err)
	}
	defer xmysql.Rollback(tx)
	row := &po.RedEnvelope{
		EnvelopeID:      id,
		SenderUID:       uint64(req.Uid),
		SenderWalletID:  owner.WalletId,
		RequestID:       req.RequestId,
		RequestHash:     hash,
		ConvID:          req.ConvId,
		EnvelopeType:    req.EnvelopeType,
		ReceiverType:    req.ReceiverType,
		TotalAmount:     req.Amount,
		TotalCount:      req.TotalCount,
		RemainingAmount: req.Amount,
		RemainingCount:  req.TotalCount,
		Wishing:         normalizedWishing(req.Wishing),
		Status:          constant.EnvelopeAvailable,
	}
	if err := s.d.Envelopes.CreateTx(ctx, tx, row); err != nil {
		if errors.Is(err, repo.ErrWalletRequestConflict) {
			if e := xmysql.Rollback(tx); e != nil {
				return nil, storageFailure("rollback repeated envelope", e)
			}
			prior, e := s.sendPrior(ctx, uint64(req.Uid), req.RequestId, hash)
			if prior == nil && e == nil {
				return nil, storageFailure("resolve envelope conflict", err)
			}
			return prior, e
		}
		return nil, storageFailure("create funded envelope", err)
	}
	if err := s.d.Passwords.CheckTx(ctx, tx, proof); err != nil {
		if code, message, ok := paysecurity.Rejection(err); ok {
			resp.Code, resp.Msg = code, message
			return resp, nil
		}
		return nil, storageFailure("recheck envelope credential", err)
	}
	wallet, err := s.d.Wallets.GetTx(ctx, tx, owner.WalletId)
	if err != nil {
		return nil, storageFailure("lock envelope wallet", err)
	}
	if wallet.Uid != uint64(req.Uid) || wallet.AssetType != constant.WalletAssetCurrency || wallet.Currency != constant.WalletCurrency {
		resp.Code = constant.WalletResultForbidden
		resp.Msg = "出资钱包身份不匹配"
		return resp, nil
	}
	now, err := xmysql.NowMillis(ctx, tx)
	if err != nil {
		return nil, storageFailure("read envelope payment time", err)
	}
	expires := now + uint64(envelopeValidity.Milliseconds())
	if err := s.d.Ledger.DebitTx(ctx, tx, wallet, req.Amount, constant.WalletBizEnvelopePay, id, now); err != nil {
		if errors.Is(err, walletledger.ErrInsufficient) {
			resp.Code = constant.WalletResultInsufficient
			resp.Msg = "可用余额不足"
			return resp, nil
		}
		if errors.Is(err, walletledger.ErrWalletRestricted) {
			resp.Code = constant.WalletResultForbidden
			resp.Msg = "钱包不允许红包支出"
			return resp, nil
		}
		return nil, storageFailure("debit envelope payment", err)
	}
	if err := s.d.Envelopes.UpdateTx(ctx, tx, id, constant.EnvelopeAvailable, map[string]any{"paid_ts": now, "created_ts": now, "updated_ts": now, "expires_ts": expires}); err != nil {
		return nil, storageFailure("record envelope deadline", err)
	}
	if err := s.d.Shares.CreateManyTx(ctx, tx, shares); err != nil {
		return nil, storageFailure("store envelope allocation", err)
	}
	if private || exclusive {
		if err := s.d.Receivers.CreateTx(ctx, tx, &po.RedEnvelopeReceiver{EnvelopeID: id, ReceiverUID: snapshot.ReceiverUID, CreatedTs: now}); err != nil {
			return nil, storageFailure("store envelope receiver", err)
		}
	}
	eventID := uint64(xsnowflake.NewSnowflakeID())
	body := &msg.RedEnvelopeMsg{
		EventId:      eventID,
		EnvelopeId:   id,
		SenderUid:    uint64(req.Uid),
		EnvelopeType: msg.RedEnvelopeType(req.EnvelopeType),
		ReceiverType: msg.RedEnvelopeReceiverType(req.ReceiverType),
		AssetType:    msg.WalletAssetType(constant.WalletAssetCurrency),
		Currency:     constant.WalletCurrency,
		TotalCount:   req.TotalCount,
		Wishing:      row.Wishing,
		PaidTs:       now,
		ExpiresTs:    expires,
	}
	frame, err := fundingwire.New(eventID, id, snapshot.Epoch, snapshot.Conversation(), body)
	if err != nil {
		return nil, storageFailure("construct committed envelope event", err)
	}
	if err := s.d.Recorder.MessageTx(ctx, tx, frame, now); err != nil {
		return nil, storageFailure("record envelope payment event", err)
	}
	if err := xmysql.Commit(tx); err != nil {
		return nil, storageFailure("commit envelope payment; query original request", err)
	}
	if err := s.ensureReady(ctx, id); err != nil {
		slog.Warn("envelope cache initialization deferred", "envelope_id", id, "error", err)
	}
	if err := s.d.Expiry.SetDeadline(ctx, cache.FundingEnvelope, id, expires); err != nil {
		slog.Warn("envelope expiry hint deferred to scan", "envelope_id", id, "error", err)
	}
	resp.Data = &pb.SendData{RequestState: constant.WalletRequestCommitted, EnvelopeId: id, ExpiresTs: expires, Status: constant.EnvelopeAvailable}
	return resp, nil
}
