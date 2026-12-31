package service

import (
	"context"
	"errors"

	"lark/domain/po"
	"lark/pkg/common/xmysql"
	"lark/pkg/common/xsnowflake"
	"lark/pkg/constant"
	pb "lark/pkg/proto/pb_friend"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"gorm.io/gorm"
)

func (s *friendService) block(ctx context.Context, req *pb.BlockReq) (*pb.BlockResp, error) {
	uid, now := uint64(req.Uid), uint64(s.nowMillis())
	if uid == req.TargetUid {
		return &pb.BlockResp{Code: constant.FRIEND_RESULT_INVALID, Msg: "不能操作自己"}, nil
	}
	tx, err := xmysql.BeginTx(ctx, s.db)
	if err != nil {
		return nil, status.Errorf(codes.Internal, "begin friend block: %v", err)
	}
	defer xmysql.Rollback(tx)
	if err := s.lockPair(ctx, tx, uid, req.TargetUid, now); err != nil {
		return nil, status.Errorf(codes.Internal, "lock friend block: %v", err)
	}
	row, err := s.blocks.GetTx(ctx, tx, uid, req.TargetUid)
	if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, status.Errorf(codes.Internal, "query user block: %v", err)
	}
	if row == nil {
		err = s.blocks.CreateTx(ctx, tx, &po.UserBlock{BlockId: uint64(xsnowflake.NewSnowflakeID()), Uid: uid, BlockedUid: req.TargetUid, CreatedTs: now, UpdatedTs: now})
	} else {
		err = s.blocks.UpdateTx(ctx, tx, uid, req.TargetUid, map[string]any{"deleted_ts": 0, "updated_ts": now})
	}
	if err != nil {
		return nil, status.Errorf(codes.Internal, "update user block: %v", err)
	}
	if row == nil || row.DeletedTs != 0 {
		if err := s.advanceBlockedContact(ctx, tx, uid, req.TargetUid, now); err != nil {
			return nil, status.Errorf(codes.Internal, "hide blocked contact: %v", err)
		}
	}
	if err := s.setBlockedConversation(ctx, tx, uid, req.TargetUid, true, now); err != nil {
		return nil, status.Errorf(codes.Internal, "hide blocked conversation: %v", err)
	}
	if err := xmysql.Commit(tx); err != nil {
		return nil, status.Errorf(codes.Internal, "commit friend block: %v", err)
	}
	return &pb.BlockResp{}, nil
}

func (s *friendService) Block(ctx context.Context, req *pb.BlockReq) (*pb.BlockResp, error) {
	ticket, err := s.cache.Invalidate(ctx, "friend")
	if err != nil {
		return nil, status.Errorf(codes.Unavailable, "invalidate friend block: %v", err)
	}
	defer s.scheduleCacheDelete(ticket)
	return s.block(ctx, req)
}
