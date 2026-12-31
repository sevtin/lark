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

func (s *groupService) update(ctx context.Context, req *pb.UpdateReq) (*pb.UpdateResp, error) {
	now := uint64(s.nowMillis())
	tx, err := xmysql.BeginTx(ctx, s.db)
	if err != nil {
		return nil, status.Errorf(codes.Internal, "begin Update: %v", err)
	}
	defer xmysql.Rollback(tx)
	conv, err := s.conversations.LockTx(ctx, tx, req.ConvId)
	if errors.Is(err, gorm.ErrRecordNotFound) || err == nil && (conv.ConvType != constant.ConversationTypeGroup || conv.ConvStatus != constant.ConversationStatusActive) {
		return &pb.UpdateResp{Code: constant.GROUP_RESULT_NOT_FOUND, Msg: "群不存在或已解散"}, nil
	}
	if err != nil {
		return nil, status.Errorf(codes.Internal, "lock Update group: %v", err)
	}
	actor, err := s.members.GetTx(ctx, tx, req.ConvId, uint64(req.Uid))
	if errors.Is(err, gorm.ErrRecordNotFound) || err == nil && actor.MemberStatus != constant.ConversationMemberActive {
		return &pb.UpdateResp{Code: constant.GROUP_RESULT_FORBIDDEN, Msg: "不是有效群成员"}, nil
	}
	if err != nil {
		return nil, status.Errorf(codes.Internal, "lock Update actor: %v", err)
	}
	if !canManage(actor, constant.ConversationAdminEditInfo) {
		return &pb.UpdateResp{Code: constant.GROUP_RESULT_FORBIDDEN, Msg: "没有操作权限"}, nil
	}
	values := map[string]any{"updated_ts": now}
	if req.ConvName != nil {
		values["conv_name"] = *req.ConvName
	}
	if req.Avatar != nil {
		values["avatar"] = *req.Avatar
	}
	if req.About != nil {
		values["about"] = *req.About
	}
	if err := s.updateConversation(ctx, tx, req.ConvId, values); err != nil {
		return nil, status.Errorf(codes.Internal, "update update: %v", err)
	}
	if err := xmysql.Commit(tx); err != nil {
		return nil, status.Errorf(codes.Internal, "commit Update: %v", err)
	}
	return &pb.UpdateResp{}, nil
}

func (s *groupService) Update(ctx context.Context, req *pb.UpdateReq) (*pb.UpdateResp, error) {
	ticket, err := s.cache.Invalidate(ctx, "group")
	if err != nil {
		return nil, status.Errorf(codes.Unavailable, "invalidate group update: %v", err)
	}
	defer s.scheduleCacheDelete(ticket)
	return s.update(ctx, req)
}
