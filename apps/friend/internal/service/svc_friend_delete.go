package service

import (
	"context"
	"errors"

	"lark/domain/po"
	"lark/pkg/common/xmysql"
	"lark/pkg/constant"
	pb "lark/pkg/proto/pb_friend"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"gorm.io/gorm"
)

func (s *friendService) delete(ctx context.Context, req *pb.DeleteReq) (*pb.DeleteResp, error) {
	uid, now := uint64(req.Uid), uint64(s.nowMillis())
	if uid == req.TargetUid {
		return &pb.DeleteResp{Code: constant.FRIEND_RESULT_INVALID, Msg: "不能操作自己"}, nil
	}
	tx, err := xmysql.BeginTx(ctx, s.db)
	if err != nil {
		return nil, status.Errorf(codes.Internal, "begin friend delete: %v", err)
	}
	defer xmysql.Rollback(tx)
	if err := s.lockPair(ctx, tx, uid, req.TargetUid, now); err != nil {
		return nil, status.Errorf(codes.Internal, "lock friend delete: %v", err)
	}
	row, err := s.friends.GetTx(ctx, tx, uid, req.TargetUid)
	if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, status.Errorf(codes.Internal, "query friend delete: %v", err)
	}
	if row != nil && row.DeletedTs == 0 {
		ver, err := s.states.AdvanceTx(ctx, tx, uid, po.UserListTypeFriend, now)
		if err != nil {
			return nil, status.Errorf(codes.Internal, "advance friend version: %v", err)
		}
		if err := s.friends.UpdateTx(ctx, tx, uid, req.TargetUid, map[string]any{"ver": ver, "updated_ts": now, "deleted_ts": now}); err != nil {
			return nil, status.Errorf(codes.Internal, "delete friend relation: %v", err)
		}
	}
	// 仅移除操作者的列表项，保留双方历史和对方的个人会话状态。
	conversation, err := s.conversations.LockPrivateTx(ctx, tx, min(uid, req.TargetUid), max(uid, req.TargetUid))
	if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, status.Errorf(codes.Internal, "query deleted friend conversation: %v", err)
	}
	if conversation != nil {
		personal, err := s.personal.GetTx(ctx, tx, uid, conversation.ConvId)
		if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, status.Errorf(codes.Internal, "query deleted friend personal conversation: %v", err)
		}
		if personal != nil && personal.RemovedTs == 0 {
			if err := s.personal.UpdateTx(ctx, tx, uid, conversation.ConvId, map[string]any{"removed_ts": now, "updated_ts": now}); err != nil {
				return nil, status.Errorf(codes.Internal, "remove deleted friend conversation: %v", err)
			}
			if err := s.syncPending.EnqueueTx(ctx, tx, uid, conversation.ConvId); err != nil {
				return nil, status.Errorf(codes.Internal, "enqueue deleted friend conversation: %v", err)
			}
		}
	}
	if err := xmysql.Commit(tx); err != nil {
		return nil, status.Errorf(codes.Internal, "commit friend delete: %v", err)
	}
	return &pb.DeleteResp{}, nil
}

func (s *friendService) Delete(ctx context.Context, req *pb.DeleteReq) (*pb.DeleteResp, error) {
	ticket, err := s.cache.Invalidate(ctx, "friend")
	if err != nil {
		return nil, status.Errorf(codes.Unavailable, "invalidate friend delete: %v", err)
	}
	defer s.scheduleCacheDelete(ticket)
	return s.delete(ctx, req)
}
