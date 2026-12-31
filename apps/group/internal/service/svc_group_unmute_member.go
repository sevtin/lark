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

func (s *groupService) unmuteMember(ctx context.Context, req *pb.UnmuteMemberReq) (*pb.UnmuteMemberResp, error) {
	now := uint64(s.nowMillis())
	tx, err := xmysql.BeginTx(ctx, s.db)
	if err != nil {
		return nil, status.Errorf(codes.Internal, "begin UnmuteMember: %v", err)
	}
	defer xmysql.Rollback(tx)
	conv, err := s.conversations.LockTx(ctx, tx, req.ConvId)
	if errors.Is(err, gorm.ErrRecordNotFound) || err == nil && (conv.ConvType != constant.ConversationTypeGroup || conv.ConvStatus != constant.ConversationStatusActive) {
		return &pb.UnmuteMemberResp{Code: constant.GROUP_RESULT_NOT_FOUND, Msg: "群不存在或已解散"}, nil
	}
	if err != nil {
		return nil, status.Errorf(codes.Internal, "lock UnmuteMember group: %v", err)
	}
	actor, err := s.members.GetTx(ctx, tx, req.ConvId, uint64(req.Uid))
	if errors.Is(err, gorm.ErrRecordNotFound) || err == nil && actor.MemberStatus != constant.ConversationMemberActive {
		return &pb.UnmuteMemberResp{Code: constant.GROUP_RESULT_FORBIDDEN, Msg: "不是有效群成员"}, nil
	}
	if err != nil {
		return nil, status.Errorf(codes.Internal, "lock UnmuteMember actor: %v", err)
	}
	if !canManage(actor, constant.ConversationAdminManageMembers) {
		return &pb.UnmuteMemberResp{Code: constant.GROUP_RESULT_FORBIDDEN, Msg: "没有操作权限"}, nil
	}
	target, err := s.members.GetTx(ctx, tx, req.ConvId, req.TargetUid)
	if errors.Is(err, gorm.ErrRecordNotFound) || err == nil && target.MemberStatus != constant.ConversationMemberActive {
		return &pb.UnmuteMemberResp{Code: constant.GROUP_RESULT_NOT_FOUND, Msg: "目标成员不存在"}, nil
	}
	if err != nil {
		return nil, status.Errorf(codes.Internal, "lock target for unmute_member: %v", err)
	}
	if !canModerate(actor, target) {
		return &pb.UnmuteMemberResp{Code: constant.GROUP_RESULT_FORBIDDEN, Msg: "不能管理自己或同级成员"}, nil
	}
	uids := []uint64{target.MemberUid}
	if err := s.lockUsers(ctx, tx, uids, now); err != nil {
		return nil, status.Errorf(codes.Internal, "lock unmute_member lists: %v", err)
	}
	conv.MemberVer++
	values := map[string]any{"updated_ts": now, "member_ver": conv.MemberVer}
	values["banned_rights"] = target.BannedRights &^ constant.ConversationRestrictMessages
	if err := s.members.UpdateTx(ctx, tx, req.ConvId, target.MemberUid, values); err != nil {
		return nil, status.Errorf(codes.Internal, "update unmute_member member: %v", err)
	}
	if err := s.projectMember(ctx, tx, req.ConvId, target, now); err != nil {
		return nil, status.Errorf(codes.Internal, "project unmute_member member: %v", err)
	}
	if err := s.updateConversation(ctx, tx, req.ConvId, map[string]any{"member_ver": conv.MemberVer, "updated_ts": now}); err != nil {
		return nil, status.Errorf(codes.Internal, "update unmute_member version: %v", err)
	}
	if err := xmysql.Commit(tx); err != nil {
		return nil, status.Errorf(codes.Internal, "commit UnmuteMember: %v", err)
	}
	return &pb.UnmuteMemberResp{}, nil
}

func (s *groupService) UnmuteMember(ctx context.Context, req *pb.UnmuteMemberReq) (*pb.UnmuteMemberResp, error) {
	ticket, err := s.cache.Invalidate(ctx, "group")
	if err != nil {
		return nil, status.Errorf(codes.Unavailable, "invalidate group unmute_member: %v", err)
	}
	defer s.scheduleCacheDelete(ticket)
	return s.unmuteMember(ctx, req)
}
