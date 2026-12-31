package service

import (
	"context"
	"errors"

	"gorm.io/gorm"

	"lark/apps/internal/funding"
	"lark/pkg/common/xmysql"
	"lark/pkg/constant"
	dto "lark/pkg/proto/dto_red"
	pb "lark/pkg/proto/pb_red"
)

func (s *redService) Detail(ctx context.Context, req *pb.DetailReq) (*pb.DetailResp, error) {
	resp := new(pb.DetailResp)
	if req.GetUid() <= 0 || req.EnvelopeId == 0 {
		resp.Code, resp.Msg = constant.WalletResultInvalid, "详情参数无效"
		return resp, nil
	}
	original, err := s.original(ctx, req.EnvelopeId)
	if errors.Is(err, gorm.ErrRecordNotFound) {
		resp.Code, resp.Msg = constant.WalletResultForbidden, "无权查看该红包"
		return resp, nil
	}
	if err != nil {
		return nil, storageFailure("read envelope detail context", err)
	}
	accessErr := s.d.Auth.ClaimAccess(ctx, req.Uid, original)
	if accessErr != nil && !errors.Is(accessErr, funding.ErrPermission) && !errors.Is(accessErr, funding.ErrEpochChanged) {
		return nil, storageFailure("authorize envelope detail", accessErr)
	}
	own, ownErr := s.d.Claims.ByUser(ctx, req.EnvelopeId, uint64(req.Uid))
	if ownErr != nil && !errors.Is(ownErr, gorm.ErrRecordNotFound) {
		return nil, storageFailure("read own envelope receipt", ownErr)
	}
	sender := original.Conversation.SenderUid == uint64(req.Uid)
	if !sender && accessErr != nil && own == nil {
		resp.Code, resp.Msg = constant.WalletResultForbidden, "无权查看该红包"
		return resp, nil
	}
	tx, err := xmysql.BeginReadOnlyTx(ctx, s.d.DB)
	if err != nil {
		return nil, storageFailure("begin envelope detail snapshot", err)
	}
	defer xmysql.Rollback(tx)
	row, err := s.d.Envelopes.ReadTx(ctx, tx, req.EnvelopeId)
	if err != nil {
		return nil, storageFailure("read envelope snapshot", err)
	}
	data := &pb.EnvelopeData{Envelope: envelopeView(row)}
	claim, err := s.d.Claims.ReadUserTx(ctx, tx, row.EnvelopeId, uint64(req.Uid))
	if err == nil {
		data.MyClaim = claimView(claim)
	} else if !errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, storageFailure("read own claim snapshot", err)
	}
	if sender || accessErr == nil {
		data.Claims, err = s.d.Claims.ListTx(ctx, tx, row.EnvelopeId, int(constant.EnvelopeMaximumShares))
		if err != nil {
			return nil, storageFailure("read envelope claims snapshot", err)
		}
	} else if data.MyClaim != nil {
		data.Claims = []*dto.ClaimView{data.MyClaim}
	}
	data.ServerTs, err = xmysql.NowMillis(ctx, tx)
	if err != nil {
		return nil, storageFailure("read envelope detail time", err)
	}
	data.CanClaim = accessErr == nil && data.MyClaim == nil && row.Status == constant.EnvelopeAvailable && data.ServerTs < row.ExpiresTs
	if err := xmysql.Commit(tx); err != nil {
		return nil, storageFailure("commit envelope detail snapshot", err)
	}
	if err := s.fillDetailDisplay(ctx, uint64(req.Uid), original, data); err != nil {
		return nil, storageFailure("fill envelope detail display", err)
	}
	resp.Data = data
	return resp, nil
}
