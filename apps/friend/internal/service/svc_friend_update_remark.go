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

func (s *friendService) updateRemark(ctx context.Context, req *pb.UpdateRemarkReq) (*pb.UpdateRemarkResp, error) {
	uid, now := uint64(req.Uid), uint64(s.nowMillis())
	if uid == req.TargetUid {
		return &pb.UpdateRemarkResp{Code: constant.FRIEND_RESULT_INVALID, Msg: "不能操作自己"}, nil
	}
	tx, err := xmysql.BeginTx(ctx, s.db)
	if err != nil {
		return nil, status.Errorf(codes.Internal, "begin friend update_remark: %v", err)
	}
	defer xmysql.Rollback(tx)
	if err := s.lockPair(ctx, tx, uid, req.TargetUid, now); err != nil {
		return nil, status.Errorf(codes.Internal, "lock friend update_remark: %v", err)
	}
	row, err := s.friends.GetTx(ctx, tx, uid, req.TargetUid)
	if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, status.Errorf(codes.Internal, "query friend mutation: %v", err)
	}
	if row == nil || row.DeletedTs != 0 {
		return &pb.UpdateRemarkResp{Code: constant.FRIEND_RESULT_NOT_FOUND, Msg: "好友不存在"}, nil
	}
	if row.Remark == req.Remark {
		return &pb.UpdateRemarkResp{}, nil
	}
	ver, err := s.states.AdvanceTx(ctx, tx, uid, po.UserListTypeFriend, now)
	if err != nil {
		return nil, status.Errorf(codes.Internal, "advance friend version: %v", err)
	}
	values := map[string]any{"ver": ver, "updated_ts": now, "remark": req.Remark}
	if err := s.friends.UpdateTx(ctx, tx, uid, req.TargetUid, values); err != nil {
		return nil, status.Errorf(codes.Internal, "update friend relation: %v", err)
	}
	if row.ConvId > 0 {
		if err := s.personal.SetRemarkTx(ctx, tx, uid, row.ConvId, req.Remark, now); err != nil {
			return nil, status.Errorf(codes.Internal, "sync friend remark: %v", err)
		}
		if err := s.syncPending.EnqueueTx(ctx, tx, uid, row.ConvId); err != nil {
			return nil, status.Errorf(codes.Internal, "enqueue friend remark sync: %v", err)
		}
	}
	if err := xmysql.Commit(tx); err != nil {
		return nil, status.Errorf(codes.Internal, "commit friend update_remark: %v", err)
	}
	return &pb.UpdateRemarkResp{}, nil
}

func (s *friendService) UpdateRemark(ctx context.Context, req *pb.UpdateRemarkReq) (*pb.UpdateRemarkResp, error) {
	ticket, err := s.cache.Invalidate(ctx, "friend")
	if err != nil {
		return nil, status.Errorf(codes.Unavailable, "invalidate friend update_remark: %v", err)
	}
	defer s.scheduleCacheDelete(ticket)
	return s.updateRemark(ctx, req)
}
