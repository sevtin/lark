package service

import (
	"context"
	"errors"
	"fmt"

	"google.golang.org/protobuf/proto"
	"gorm.io/gorm"

	"lark/apps/internal/funding"
	"lark/domain/cache"
	"lark/domain/po"
	"lark/pkg/common/xmysql"
	"lark/pkg/common/xsnowflake"
	"lark/pkg/constant"
	"lark/pkg/fundingwire"
	dto "lark/pkg/proto/dto_red"
	mq "lark/pkg/proto/pb_mq"
	msg "lark/pkg/proto/pb_msg"
	pb "lark/pkg/proto/pb_red"
	"lark/pkg/walletledger"
)

func (s *redService) Claim(ctx context.Context, req *pb.ClaimReq) (*pb.ClaimResp, error) {
	resp := new(pb.ClaimResp)
	if req.GetUid() <= 0 || req.EnvelopeId == 0 {
		resp.Code, resp.Msg = constant.WalletResultInvalid, "领取参数无效"
		return resp, nil
	}
	prior, err := s.d.Claims.ByUser(ctx, req.EnvelopeId, uint64(req.Uid))
	if err == nil {
		resp.Data = claimView(prior)
		return resp, nil
	}
	if !errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, storageFailure("find prior envelope claim", err)
	}
	original, err := s.original(ctx, req.EnvelopeId)
	if err != nil {
		return nil, storageFailure("read envelope origin", err)
	}
	if original.Conversation.ConvType == constant.ConversationTypePrivate {
		allowed, err := s.d.Receivers.Contains(ctx, req.EnvelopeId, uint64(req.Uid))
		if err != nil {
			return nil, storageFailure("read envelope eligibility", err)
		}
		if !allowed {
			resp.Code, resp.Msg = constant.WalletResultForbidden, "无权领取该红包"
			return resp, nil
		}
	}
	if err := s.d.Auth.ClaimAccess(ctx, req.Uid, original); err != nil {
		if errors.Is(err, funding.ErrPermission) || errors.Is(err, funding.ErrEpochChanged) {
			resp.Code, resp.Msg = constant.WalletResultForbidden, "当前关系或数据代次不允许新增领取"
			return resp, nil
		}
		return nil, storageFailure("authorize envelope claim", err)
	}
	wallet, err := s.d.Wallets.ByOwner(ctx, uint64(req.Uid), constant.WalletCurrency)
	if errors.Is(err, gorm.ErrRecordNotFound) {
		resp.Code, resp.Msg = constant.WalletResultNotInitialized, "收款钱包未初始化"
		return resp, nil
	}
	if err != nil {
		return nil, storageFailure("find envelope receiving wallet", err)
	}
	now, err := xmysql.NowMillis(ctx, s.d.DB)
	if err != nil {
		return nil, storageFailure("read envelope reserve time", err)
	}
	reservation, err := s.d.Cache.Reserve(ctx, req.EnvelopeId, uint64(req.Uid), now)
	if errors.Is(err, cache.ErrEnvelopeNotReady) {
		if buildErr := s.ensureReady(ctx, req.EnvelopeId); buildErr != nil && !errors.Is(buildErr, cache.ErrEnvelopeNotReady) && !errors.Is(buildErr, cache.ErrEnvelopeExpired) {
			return nil, storageFailure("restore envelope cache", buildErr)
		}
		reservation, err = s.d.Cache.Reserve(ctx, req.EnvelopeId, uint64(req.Uid), now)
	}
	if err != nil {
		if errors.Is(err, cache.ErrEnvelopeNotReady) || errors.Is(err, cache.ErrEnvelopeCandidatesPending) || errors.Is(err, cache.ErrEnvelopeExpired) {
			// Redis空/到期不是终态；在主单锁后再次确认本人结果及期限。
			return s.claimWithoutCandidate(ctx, req)
		}
		return nil, storageFailure("reserve envelope share", err)
	}
	defer s.cleanupReservation(ctx, reservation)
	result, code, err := s.commitClaim(ctx, reservation, wallet.WalletId, original)
	if err != nil {
		return nil, storageFailure("settle envelope claim", err)
	}
	resp.Code, resp.Data = code, result
	switch code {
	case constant.WalletResultExpired:
		resp.Msg = "红包已到期，等待退回"
	case constant.WalletResultSettled:
		resp.Msg = "红包已结束"
	case constant.WalletResultProcessing:
		resp.Msg = "领取处理中，请查询原红包"
	case constant.WalletResultOverflow:
		resp.Msg = "收款余额超过上限"
	case constant.WalletResultForbidden:
		resp.Msg = "收款钱包状态受限"
	}
	return resp, nil
}

func (s *redService) claimWithoutCandidate(ctx context.Context, req *pb.ClaimReq) (*pb.ClaimResp, error) {
	tx, err := xmysql.BeginTx(ctx, s.d.DB)
	if err != nil {
		return nil, storageFailure("begin envelope result check", err)
	}
	defer xmysql.Rollback(tx)
	row, err := s.d.Envelopes.GetTx(ctx, tx, req.EnvelopeId)
	if err != nil {
		return nil, storageFailure("lock envelope result check", err)
	}
	claim, err := s.d.Claims.ByUserTx(ctx, tx, req.EnvelopeId, uint64(req.Uid))
	if err == nil {
		return &pb.ClaimResp{Data: claimView(claim)}, nil
	}
	if !errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, storageFailure("confirm own claim", err)
	}
	now, err := xmysql.NowMillis(ctx, tx)
	if err != nil {
		return nil, storageFailure("read envelope deadline", err)
	}
	if row.Status != constant.EnvelopeAvailable {
		return &pb.ClaimResp{Code: constant.WalletResultSettled, Msg: "红包已结束或正在退回"}, nil
	}
	if now >= row.ExpiresTs {
		return &pb.ClaimResp{Code: constant.WalletResultExpired, Msg: "红包已到期"}, nil
	}
	return &pb.ClaimResp{Code: constant.WalletResultProcessing, Msg: "领取处理中，请稍后查询原红包"}, nil
}

func (s *redService) commitClaim(ctx context.Context, candidate *cache.EnvelopeReservation, walletID uint64, original *mq.MQFundingEvent) (*dto.ClaimView, int32, error) {
	tx, err := xmysql.BeginTx(ctx, s.d.DB)
	if err != nil {
		return nil, 0, err
	}
	defer xmysql.Rollback(tx)
	row, err := s.d.Envelopes.GetTx(ctx, tx, candidate.EnvelopeID)
	if err != nil {
		return nil, 0, err
	}
	prior, err := s.d.Claims.ByUserTx(ctx, tx, row.EnvelopeId, candidate.UID)
	if err == nil {
		return claimView(prior), 0, nil
	}
	if !errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, 0, err
	}
	if (original.Conversation.ConvType == constant.ConversationTypePrivate && original.Conversation.ReceiverUid != candidate.UID) || row.SenderUid != original.Conversation.SenderUid || row.ConvId != original.Conversation.ConvId {
		return nil, 0, funding.ErrPermission
	}
	if row.Status != constant.EnvelopeAvailable {
		return nil, constant.WalletResultSettled, nil
	}
	accepted, err := xmysql.NowMillis(ctx, tx)
	if err != nil {
		return nil, 0, err
	}
	if accepted >= row.ExpiresTs {
		return nil, constant.WalletResultExpired, nil
	}
	share, err := s.d.Shares.GetTx(ctx, tx, row.EnvelopeId, candidate.ShareNo)
	if err != nil {
		return nil, 0, err
	}
	if share.Amount != candidate.Amount || share.Amount == 0 || share.Amount > row.RemainingAmount || row.RemainingCount == 0 {
		return nil, 0, fmt.Errorf("candidate differs from immutable allocation")
	}
	_, err = s.d.Claims.ByShareTx(ctx, tx, row.EnvelopeId, candidate.ShareNo)
	if err == nil {
		return nil, constant.WalletResultProcessing, nil
	}
	if !errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, 0, err
	}
	wallet, err := s.d.Wallets.GetTx(ctx, tx, walletID)
	if err != nil {
		return nil, 0, err
	}
	if wallet.Uid != candidate.UID || wallet.Currency != constant.WalletCurrency || wallet.AssetType != constant.WalletAssetCurrency {
		return nil, 0, funding.ErrPermission
	}
	now, err := xmysql.NowMillis(ctx, tx)
	if err != nil {
		return nil, 0, err
	}
	id := uint64(xsnowflake.NewSnowflakeID())
	if err := s.d.Ledger.CreditTx(ctx, tx, wallet, share.Amount, constant.WalletBizEnvelopeClaim, id, now); err != nil {
		if errors.Is(err, walletledger.ErrOverflow) {
			return nil, constant.WalletResultOverflow, nil
		}
		if errors.Is(err, walletledger.ErrWalletRestricted) {
			return nil, constant.WalletResultForbidden, nil
		}
		return nil, 0, err
	}
	values := map[string]any{"remaining_amount": row.RemainingAmount - share.Amount, "remaining_count": row.RemainingCount - 1, "updated_ts": now}
	if row.RemainingCount == 1 {
		if row.RemainingAmount != share.Amount {
			return nil, 0, errors.New("final share violates money conservation")
		}
		values["status"], values["finished_ts"] = constant.EnvelopeClaimed, now
	}
	if err := s.d.Envelopes.UpdateTx(ctx, tx, row.EnvelopeId, constant.EnvelopeAvailable, values); err != nil {
		return nil, 0, err
	}
	claim := &po.RedEnvelopeClaim{
		ClaimID:          id,
		EnvelopeID:       row.EnvelopeId,
		ShareNo:          share.ShareNo,
		ReceiverUID:      candidate.UID,
		ReceiverWalletID: walletID,
		Amount:           share.Amount,
		ClaimedTs:        now,
	}
	if err := s.d.Claims.CreateTx(ctx, tx, claim); err != nil {
		return nil, 0, err
	}
	eventID := uint64(xsnowflake.NewSnowflakeID())
	body := &msg.RedEnvelopeClaimMsg{
		EventId:     eventID,
		ClaimId:     id,
		EnvelopeId:  row.EnvelopeId,
		SenderUid:   row.SenderUid,
		ReceiverUid: candidate.UID,
		AssetType:   msg.WalletAssetType(constant.WalletAssetCurrency),
		Currency:    constant.WalletCurrency,
		Amount:      share.Amount,
		ClaimedTs:   now,
	}
	route := proto.Clone(original.Conversation).(*mq.FundingConversation)
	if route.ConvType == constant.ConversationTypeGroup {
		route.ReceiverUid = candidate.UID
	}
	frame, err := fundingwire.New(eventID, id, original.ServerEpoch, route, body)
	if err != nil {
		return nil, 0, err
	}
	if err := s.d.Recorder.MessageTx(ctx, tx, frame, now); err != nil {
		return nil, 0, err
	}
	if err := xmysql.Commit(tx); err != nil {
		return nil, 0, fmt.Errorf("commit envelope claim; query original envelope: %w", err)
	}
	return &dto.ClaimView{ClaimId: id, EnvelopeId: row.EnvelopeId, ReceiverUid: candidate.UID, Amount: share.Amount, ClaimedTs: now}, 0, nil
}
