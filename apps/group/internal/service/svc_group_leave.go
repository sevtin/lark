package service

import (
	"context"
	"errors"

	"lark/pkg/common/xmysql"
	"lark/pkg/constant"
	pb "lark/pkg/proto/pb_group"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"gorm.io/gorm"
)

func (s *groupService) leave(ctx context.Context, req *pb.LeaveReq) (*pb.LeaveResp, error) {
	now := uint64(s.nowMillis())
	tx, err := xmysql.BeginTx(ctx, s.db)
	if err != nil {
		return nil, status.Errorf(codes.Internal, "begin Leave: %v", err)
	}
	defer xmysql.Rollback(tx)
	conv, err := s.conversations.LockTx(ctx, tx, req.ConvId)
	if errors.Is(err, gorm.ErrRecordNotFound) || err == nil && (conv.ConvType != constant.ConversationTypeGroup || conv.ConvStatus != constant.ConversationStatusActive) {
		return &pb.LeaveResp{Code: constant.GROUP_RESULT_NOT_FOUND, Msg: "群不存在或已解散"}, nil
	}
	if err != nil {
		return nil, status.Errorf(codes.Internal, "lock Leave group: %v", err)
	}
	actor, err := s.members.GetTx(ctx, tx, req.ConvId, uint64(req.Uid))
	if errors.Is(err, gorm.ErrRecordNotFound) || err == nil && actor.MemberStatus != constant.ConversationMemberActive {
		return &pb.LeaveResp{Code: constant.GROUP_RESULT_FORBIDDEN, Msg: "不是有效群成员"}, nil
	}
	if err != nil {
		return nil, status.Errorf(codes.Internal, "lock Leave actor: %v", err)
	}
	if actor.Role == constant.ConversationRoleOwner {
		return &pb.LeaveResp{Code: constant.GROUP_RESULT_CONFLICT, Msg: "群主请先转让群主或解散群"}, nil
	}
	uids := []uint64{uint64(req.Uid)}
	if err := s.lockUsers(ctx, tx, uids, now); err != nil {
		return nil, status.Errorf(codes.Internal, "lock leave list states: %v", err)
	}
	for _, uid := range uids {
		member, err := s.members.GetTx(ctx, tx, req.ConvId, uid)
		if errors.Is(err, gorm.ErrRecordNotFound) || err == nil && member.MemberStatus != constant.ConversationMemberActive {
			return &pb.LeaveResp{Code: constant.GROUP_RESULT_NOT_FOUND, Msg: "成员不存在"}, nil
		}
		if err != nil {
			return nil, status.Errorf(codes.Internal, "lock leave target: %v", err)
		}
		if err := s.leaveMember(ctx, tx, conv, member, constant.ConversationMemberLeft, now); err != nil {
			return nil, status.Errorf(codes.Internal, "apply leave: %v", err)
		}
	}
	if err := xmysql.Commit(tx); err != nil {
		return nil, status.Errorf(codes.Internal, "commit Leave: %v", err)
	}
	return &pb.LeaveResp{}, nil
}

func (s *groupService) Leave(ctx context.Context, req *pb.LeaveReq) (*pb.LeaveResp, error) {
	ticket, err := s.cache.Invalidate(ctx, "group")
	if err != nil {
		return nil, status.Errorf(codes.Unavailable, "invalidate group leave: %v", err)
	}
	defer s.scheduleCacheDelete(ticket)
	return s.leave(ctx, req)
}
