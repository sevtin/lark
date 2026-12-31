package service

import (
	"context"
	"errors"
	event "lark/pkg/proto/pb_event"
	"log/slog"

	"lark/pkg/common/xmysql"
	"lark/pkg/constant"
	pb "lark/pkg/proto/pb_group"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"gorm.io/gorm"
)

func (s *groupService) removeMember(ctx context.Context, req *pb.RemoveMemberReq) (*pb.RemoveMemberResp, error) {
	now := uint64(s.nowMillis())
	tx, err := xmysql.BeginTx(ctx, s.db)
	if err != nil {
		return nil, status.Errorf(codes.Internal, "begin RemoveMember: %v", err)
	}
	defer xmysql.Rollback(tx)
	conv, err := s.conversations.LockTx(ctx, tx, req.ConvId)
	if errors.Is(err, gorm.ErrRecordNotFound) || err == nil && (conv.ConvType != constant.ConversationTypeGroup || conv.ConvStatus != constant.ConversationStatusActive) {
		return &pb.RemoveMemberResp{Code: constant.GROUP_RESULT_NOT_FOUND, Msg: "群不存在或已解散"}, nil
	}
	if err != nil {
		return nil, status.Errorf(codes.Internal, "lock RemoveMember group: %v", err)
	}
	actor, err := s.members.GetTx(ctx, tx, req.ConvId, uint64(req.Uid))
	if errors.Is(err, gorm.ErrRecordNotFound) || err == nil && actor.MemberStatus != constant.ConversationMemberActive {
		return &pb.RemoveMemberResp{Code: constant.GROUP_RESULT_FORBIDDEN, Msg: "不是有效群成员"}, nil
	}
	if err != nil {
		return nil, status.Errorf(codes.Internal, "lock RemoveMember actor: %v", err)
	}
	if !canManage(actor, constant.ConversationAdminManageMembers) {
		return &pb.RemoveMemberResp{Code: constant.GROUP_RESULT_FORBIDDEN, Msg: "没有操作权限"}, nil
	}
	uids := []uint64{req.TargetUid}
	if err := s.lockUsers(ctx, tx, uids, now); err != nil {
		return nil, status.Errorf(codes.Internal, "lock remove_member list states: %v", err)
	}
	for _, uid := range uids {
		member, err := s.members.GetTx(ctx, tx, req.ConvId, uid)
		if errors.Is(err, gorm.ErrRecordNotFound) || err == nil && member.MemberStatus != constant.ConversationMemberActive {
			return &pb.RemoveMemberResp{Code: constant.GROUP_RESULT_NOT_FOUND, Msg: "成员不存在"}, nil
		}
		if err != nil {
			return nil, status.Errorf(codes.Internal, "lock remove_member target: %v", err)
		}
		if !canModerate(actor, member) {
			return &pb.RemoveMemberResp{Code: constant.GROUP_RESULT_FORBIDDEN, Msg: "不能移除自己或同级成员"}, nil
		}
		if err := s.leaveMember(ctx, tx, conv, member, constant.ConversationMemberRemoved, now); err != nil {
			return nil, status.Errorf(codes.Internal, "apply remove_member: %v", err)
		}
	}
	if err := xmysql.Commit(tx); err != nil {
		return nil, status.Errorf(codes.Internal, "commit RemoveMember: %v", err)
	}
	body := &event.GroupMemberRemovedEvent{
		ConvId:    req.ConvId,
		MemberUid: req.TargetUid,
		MemberVer: conv.MemberVer,
		LeftTs:    now,
	}
	if err := s.events.Send(ctx, []uint64{req.TargetUid}, uint64(req.Uid), event.EventType_EVENT_TYPE_GROUP_MEMBER_REMOVED, body); err != nil {
		slog.Error("publish removed group member event", "conv_id", req.ConvId, "error", err)
	}
	return &pb.RemoveMemberResp{}, nil
}

func (s *groupService) RemoveMember(ctx context.Context, req *pb.RemoveMemberReq) (*pb.RemoveMemberResp, error) {
	ticket, err := s.cache.Invalidate(ctx, "group")
	if err != nil {
		return nil, status.Errorf(codes.Unavailable, "invalidate group remove_member: %v", err)
	}
	defer s.scheduleCacheDelete(ticket)
	return s.removeMember(ctx, req)
}
