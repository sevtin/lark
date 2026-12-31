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

func (s *friendService) unblock(ctx context.Context, req *pb.UnblockReq) (*pb.UnblockResp, error) {
	uid, now := uint64(req.Uid), uint64(s.nowMillis())
	if uid == req.TargetUid {
		return &pb.UnblockResp{Code: constant.FRIEND_RESULT_INVALID, Msg: "不能操作自己"}, nil
	}
	tx, err := xmysql.BeginTx(ctx, s.db)
	if err != nil {
		return nil, status.Errorf(codes.Internal, "begin friend unblock: %v", err)
	}
	defer xmysql.Rollback(tx)
	if err := s.lockPair(ctx, tx, uid, req.TargetUid, now); err != nil {
		return nil, status.Errorf(codes.Internal, "lock friend unblock: %v", err)
	}
	row, err := s.blocks.GetTx(ctx, tx, uid, req.TargetUid)
	if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, status.Errorf(codes.Internal, "query user block: %v", err)
	}
	if row != nil {
		err = s.blocks.UpdateTx(ctx, tx, uid, req.TargetUid, map[string]any{"deleted_ts": now, "updated_ts": now})
	} else {
		err = nil
	}
	if err != nil {
		return nil, status.Errorf(codes.Internal, "update user block: %v", err)
	}
	if row != nil && row.DeletedTs == 0 {
		if err := s.advanceBlockedContact(ctx, tx, uid, req.TargetUid, now); err != nil {
			return nil, status.Errorf(codes.Internal, "restore unblocked contact: %v", err)
		}
		if err := s.setBlockedConversation(ctx, tx, uid, req.TargetUid, false, now); err != nil {
			return nil, status.Errorf(codes.Internal, "restore unblocked conversation: %v", err)
		}
	}
	if err := xmysql.Commit(tx); err != nil {
		return nil, status.Errorf(codes.Internal, "commit friend unblock: %v", err)
	}
	return &pb.UnblockResp{}, nil
}

func (s *friendService) Unblock(ctx context.Context, req *pb.UnblockReq) (*pb.UnblockResp, error) {
	ticket, err := s.cache.Invalidate(ctx, "friend")
	if err != nil {
		return nil, status.Errorf(codes.Unavailable, "invalidate friend unblock: %v", err)
	}
	defer s.scheduleCacheDelete(ticket)
	return s.unblock(ctx, req)
}
