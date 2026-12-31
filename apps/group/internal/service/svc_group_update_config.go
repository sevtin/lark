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

func (s *groupService) updateConfig(ctx context.Context, req *pb.UpdateConfigReq) (*pb.UpdateConfigResp, error) {
	now := uint64(s.nowMillis())
	tx, err := xmysql.BeginTx(ctx, s.db)
	if err != nil {
		return nil, status.Errorf(codes.Internal, "begin UpdateConfig: %v", err)
	}
	defer xmysql.Rollback(tx)
	conv, err := s.conversations.LockTx(ctx, tx, req.ConvId)
	if errors.Is(err, gorm.ErrRecordNotFound) || err == nil && (conv.ConvType != constant.ConversationTypeGroup || conv.ConvStatus != constant.ConversationStatusActive) {
		return &pb.UpdateConfigResp{Code: constant.GROUP_RESULT_NOT_FOUND, Msg: "群不存在或已解散"}, nil
	}
	if err != nil {
		return nil, status.Errorf(codes.Internal, "lock UpdateConfig group: %v", err)
	}
	actor, err := s.members.GetTx(ctx, tx, req.ConvId, uint64(req.Uid))
	if errors.Is(err, gorm.ErrRecordNotFound) || err == nil && actor.MemberStatus != constant.ConversationMemberActive {
		return &pb.UpdateConfigResp{Code: constant.GROUP_RESULT_FORBIDDEN, Msg: "不是有效群成员"}, nil
	}
	if err != nil {
		return nil, status.Errorf(codes.Internal, "lock UpdateConfig actor: %v", err)
	}
	if actor.Role != constant.ConversationRoleOwner {
		return &pb.UpdateConfigResp{Code: constant.GROUP_RESULT_FORBIDDEN, Msg: "没有操作权限"}, nil
	}
	cfg, err := s.configs.GetTx(ctx, tx, req.ConvId)
	if err != nil {
		return nil, status.Errorf(codes.Internal, "lock group config: %v", err)
	}
	_ = cfg
	if req.MemberLimit != nil && *req.MemberLimit < conv.MemberCount {
		return &pb.UpdateConfigResp{Code: constant.GROUP_RESULT_CONFLICT, Msg: "人数上限小于现有人数"}, nil
	}
	values := map[string]any{"updated_ts": now}
	if req.JoinPolicy != nil {
		values["join_policy"] = *req.JoinPolicy
	}
	if req.InvitePolicy != nil {
		values["invite_policy"] = *req.InvitePolicy
	}
	if req.MentionAllPolicy != nil {
		values["mention_all_policy"] = *req.MentionAllPolicy
	}
	if req.SearchEnabled != nil {
		values["search_enabled"] = *req.SearchEnabled
	}
	if req.HistoryVisible != nil {
		values["history_visible"] = *req.HistoryVisible
	}
	if req.MemberLimit != nil {
		values["member_limit"] = *req.MemberLimit
	}
	if err := s.configs.UpdateTx(ctx, tx, req.ConvId, values); err != nil {
		return nil, status.Errorf(codes.Internal, "update group config: %v", err)
	}
	if err := xmysql.Commit(tx); err != nil {
		return nil, status.Errorf(codes.Internal, "commit UpdateConfig: %v", err)
	}
	return &pb.UpdateConfigResp{}, nil
}

func (s *groupService) UpdateConfig(ctx context.Context, req *pb.UpdateConfigReq) (*pb.UpdateConfigResp, error) {
	ticket, err := s.cache.Invalidate(ctx, "group")
	if err != nil {
		return nil, status.Errorf(codes.Unavailable, "invalidate group update_config: %v", err)
	}
	defer s.scheduleCacheDelete(ticket)
	return s.updateConfig(ctx, req)
}
