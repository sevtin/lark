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

func (s *groupService) transferOwnership(ctx context.Context, req *pb.TransferOwnershipReq) (*pb.TransferOwnershipResp, error) {
	now := uint64(s.nowMillis())
	tx, err := xmysql.BeginTx(ctx, s.db)
	if err != nil {
		return nil, status.Errorf(codes.Internal, "begin TransferOwnership: %v", err)
	}
	defer xmysql.Rollback(tx)
	conv, err := s.conversations.LockTx(ctx, tx, req.ConvId)
	if errors.Is(err, gorm.ErrRecordNotFound) || err == nil && (conv.ConvType != constant.ConversationTypeGroup || conv.ConvStatus != constant.ConversationStatusActive) {
		return &pb.TransferOwnershipResp{Code: constant.GROUP_RESULT_NOT_FOUND, Msg: "群不存在或已解散"}, nil
	}
	if err != nil {
		return nil, status.Errorf(codes.Internal, "lock TransferOwnership group: %v", err)
	}
	actor, err := s.members.GetTx(ctx, tx, req.ConvId, uint64(req.Uid))
	if errors.Is(err, gorm.ErrRecordNotFound) || err == nil && actor.MemberStatus != constant.ConversationMemberActive {
		return &pb.TransferOwnershipResp{Code: constant.GROUP_RESULT_FORBIDDEN, Msg: "不是有效群成员"}, nil
	}
	if err != nil {
		return nil, status.Errorf(codes.Internal, "lock TransferOwnership actor: %v", err)
	}
	if actor.Role != constant.ConversationRoleOwner {
		return &pb.TransferOwnershipResp{Code: constant.GROUP_RESULT_FORBIDDEN, Msg: "没有操作权限"}, nil
	}
	target, err := s.members.GetTx(ctx, tx, req.ConvId, req.TargetUid)
	if errors.Is(err, gorm.ErrRecordNotFound) || err == nil && target.MemberStatus != constant.ConversationMemberActive {
		return &pb.TransferOwnershipResp{Code: constant.GROUP_RESULT_NOT_FOUND, Msg: "目标成员不存在"}, nil
	}
	if err != nil {
		return nil, status.Errorf(codes.Internal, "lock target for transfer_ownership: %v", err)
	}
	if target.MemberUid == uint64(req.Uid) || target.Role == constant.ConversationRoleOwner {
		return &pb.TransferOwnershipResp{Code: constant.GROUP_RESULT_CONFLICT, Msg: "操作状态冲突"}, nil
	}
	uids := []uint64{target.MemberUid}
	uids = append(uids, uint64(req.Uid))
	if err := s.lockUsers(ctx, tx, uids, now); err != nil {
		return nil, status.Errorf(codes.Internal, "lock transfer_ownership lists: %v", err)
	}
	conv.MemberVer++
	values := map[string]any{"updated_ts": now, "member_ver": conv.MemberVer}
	values["role"] = constant.ConversationRoleOwner
	values["admin_rights"] = 0
	target.Role = 2
	if err := s.members.UpdateTx(ctx, tx, req.ConvId, target.MemberUid, values); err != nil {
		return nil, status.Errorf(codes.Internal, "update transfer_ownership member: %v", err)
	}
	if err := s.projectMember(ctx, tx, req.ConvId, target, now); err != nil {
		return nil, status.Errorf(codes.Internal, "project transfer_ownership member: %v", err)
	}
	actor.Role = 0
	if err := s.members.UpdateTx(ctx, tx, req.ConvId, actor.MemberUid, map[string]any{"role": constant.ConversationRoleMember, "admin_rights": 0, "member_ver": conv.MemberVer, "updated_ts": now}); err != nil {
		return nil, status.Errorf(codes.Internal, "demote previous owner: %v", err)
	}
	if err := s.projectMember(ctx, tx, req.ConvId, actor, now); err != nil {
		return nil, status.Errorf(codes.Internal, "project previous owner: %v", err)
	}
	if err := s.updateConversation(ctx, tx, req.ConvId, map[string]any{"member_ver": conv.MemberVer, "updated_ts": now}); err != nil {
		return nil, status.Errorf(codes.Internal, "update transfer_ownership version: %v", err)
	}
	if err := xmysql.Commit(tx); err != nil {
		return nil, status.Errorf(codes.Internal, "commit TransferOwnership: %v", err)
	}
	return &pb.TransferOwnershipResp{}, nil
}

func (s *groupService) TransferOwnership(ctx context.Context, req *pb.TransferOwnershipReq) (*pb.TransferOwnershipResp, error) {
	ticket, err := s.cache.Invalidate(ctx, "group")
	if err != nil {
		return nil, status.Errorf(codes.Unavailable, "invalidate group transfer_ownership: %v", err)
	}
	defer s.scheduleCacheDelete(ticket)
	return s.transferOwnership(ctx, req)
}
