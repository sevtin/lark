package service

import (
	"context"
	"errors"

	"lark/pkg/common/xmysql"
	"lark/pkg/constant"
	pb "lark/pkg/proto/pb_friend"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"gorm.io/gorm"
)

func (s *friendService) rejectRequest(ctx context.Context, req *pb.RejectRequestReq) (*pb.RejectRequestResp, error) {
	row, err := s.requests.Get(ctx, req.RequestId)
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return &pb.RejectRequestResp{Code: constant.FRIEND_RESULT_NOT_FOUND, Msg: "申请不存在"}, nil
	}
	if err != nil {
		return nil, status.Errorf(codes.Internal, "query friend request: %v", err)
	}
	if row.ReceiverUid != uint64(req.Uid) {
		return &pb.RejectRequestResp{Code: constant.FRIEND_RESULT_FORBIDDEN, Msg: "只能处理收到的申请"}, nil
	}
	now := uint64(s.nowMillis())
	tx, err := xmysql.BeginTx(ctx, s.db)
	if err != nil {
		return nil, status.Errorf(codes.Internal, "begin reject_request: %v", err)
	}
	defer xmysql.Rollback(tx)
	if err := s.lockPair(ctx, tx, row.SenderUid, row.ReceiverUid, now); err != nil {
		return nil, status.Errorf(codes.Internal, "lock approval pair: %v", err)
	}
	row, err = s.requests.GetTx(ctx, tx, req.RequestId)
	if err != nil {
		return nil, status.Errorf(codes.Internal, "lock friend request: %v", err)
	}
	if row.Status != constant.SocialRequestPending {
		return &pb.RejectRequestResp{Code: constant.FRIEND_RESULT_CONFLICT, Msg: "申请已处理"}, nil
	}
	if row.ExpiresTs > 0 && row.ExpiresTs <= now {
		if err := s.requests.UpdateTx(ctx, tx, req.RequestId, map[string]any{"status": constant.SocialRequestExpired, "handled_ts": now, "updated_ts": now}); err != nil {
			return nil, status.Errorf(codes.Internal, "expire friend approval: %v", err)
		}
		if err := xmysql.Commit(tx); err != nil {
			return nil, status.Errorf(codes.Internal, "commit expiration: %v", err)
		}
		return &pb.RejectRequestResp{Code: constant.FRIEND_RESULT_CONFLICT, Msg: "申请已过期"}, nil
	}
	if err := s.requests.UpdateTx(ctx, tx, req.RequestId, map[string]any{"status": constant.SocialRequestRejected, "handler_uid": req.Uid, "handle_msg": req.HandleMsg, "handled_ts": now, "updated_ts": now}); err != nil {
		return nil, status.Errorf(codes.Internal, "handle friend request: %v", err)
	}
	if err := xmysql.Commit(tx); err != nil {
		return nil, status.Errorf(codes.Internal, "commit reject_request: %v", err)
	}
	return &pb.RejectRequestResp{}, nil
}

func (s *friendService) RejectRequest(ctx context.Context, req *pb.RejectRequestReq) (*pb.RejectRequestResp, error) {
	ticket, err := s.cache.Invalidate(ctx, "friend")
	if err != nil {
		return nil, status.Errorf(codes.Unavailable, "invalidate friend reject_request: %v", err)
	}
	defer s.scheduleCacheDelete(ticket)
	return s.rejectRequest(ctx, req)
}
