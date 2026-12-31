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

func (s *groupService) dissolve(ctx context.Context, req *pb.DissolveReq) (*pb.DissolveResp, error) {
	now := uint64(s.nowMillis())
	tx, err := xmysql.BeginTx(ctx, s.db)
	if err != nil {
		return nil, status.Errorf(codes.Internal, "begin Dissolve: %v", err)
	}
	defer xmysql.Rollback(tx)
	conv, err := s.conversations.LockTx(ctx, tx, req.ConvId)
	if errors.Is(err, gorm.ErrRecordNotFound) || err == nil && (conv.ConvType != constant.ConversationTypeGroup || conv.ConvStatus != constant.ConversationStatusActive) {
		return &pb.DissolveResp{Code: constant.GROUP_RESULT_NOT_FOUND, Msg: "群不存在或已解散"}, nil
	}
	if err != nil {
		return nil, status.Errorf(codes.Internal, "lock Dissolve group: %v", err)
	}
	actor, err := s.members.GetTx(ctx, tx, req.ConvId, uint64(req.Uid))
	if errors.Is(err, gorm.ErrRecordNotFound) || err == nil && actor.MemberStatus != constant.ConversationMemberActive {
		return &pb.DissolveResp{Code: constant.GROUP_RESULT_FORBIDDEN, Msg: "不是有效群成员"}, nil
	}
	if err != nil {
		return nil, status.Errorf(codes.Internal, "lock Dissolve actor: %v", err)
	}
	if actor.Role != constant.ConversationRoleOwner {
		return &pb.DissolveResp{Code: constant.GROUP_RESULT_FORBIDDEN, Msg: "没有操作权限"}, nil
	}
	uids, err := s.members.ActiveUIDsTx(ctx, tx, req.ConvId)
	if err != nil {
		return nil, status.Errorf(codes.Internal, "list dissolve members: %v", err)
	}
	if err := s.lockUsers(ctx, tx, uids, now); err != nil {
		return nil, status.Errorf(codes.Internal, "lock dissolve list states: %v", err)
	}
	for _, uid := range uids {
		member, err := s.members.GetTx(ctx, tx, req.ConvId, uid)
		if errors.Is(err, gorm.ErrRecordNotFound) || err == nil && member.MemberStatus != constant.ConversationMemberActive {
			return &pb.DissolveResp{Code: constant.GROUP_RESULT_NOT_FOUND, Msg: "成员不存在"}, nil
		}
		if err != nil {
			return nil, status.Errorf(codes.Internal, "lock dissolve target: %v", err)
		}
		if err := s.leaveMember(ctx, tx, conv, member, constant.ConversationMemberRemoved, now); err != nil {
			return nil, status.Errorf(codes.Internal, "apply dissolve: %v", err)
		}
	}
	if err := s.updateConversation(ctx, tx, req.ConvId, map[string]any{"conv_status": constant.ConversationStatusClosed, "updated_ts": now}); err != nil {
		return nil, status.Errorf(codes.Internal, "close dissolved group: %v", err)
	}
	if err := xmysql.Commit(tx); err != nil {
		return nil, status.Errorf(codes.Internal, "commit Dissolve: %v", err)
	}
	return &pb.DissolveResp{}, nil
}

func (s *groupService) Dissolve(ctx context.Context, req *pb.DissolveReq) (*pb.DissolveResp, error) {
	ticket, err := s.cache.Invalidate(ctx, "group")
	if err != nil {
		return nil, status.Errorf(codes.Unavailable, "invalidate group dissolve: %v", err)
	}
	defer s.scheduleCacheDelete(ticket)
	return s.dissolve(ctx, req)
}
