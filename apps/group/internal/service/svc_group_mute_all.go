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

func (s *groupService) muteAll(ctx context.Context, req *pb.MuteAllReq) (*pb.MuteAllResp, error) {
	now := uint64(s.nowMillis())
	tx, err := xmysql.BeginTx(ctx, s.db)
	if err != nil {
		return nil, status.Errorf(codes.Internal, "begin MuteAll: %v", err)
	}
	defer xmysql.Rollback(tx)
	conv, err := s.conversations.LockTx(ctx, tx, req.ConvId)
	if errors.Is(err, gorm.ErrRecordNotFound) || err == nil && (conv.ConvType != constant.ConversationTypeGroup || conv.ConvStatus != constant.ConversationStatusActive) {
		return &pb.MuteAllResp{Code: constant.GROUP_RESULT_NOT_FOUND, Msg: "群不存在或已解散"}, nil
	}
	if err != nil {
		return nil, status.Errorf(codes.Internal, "lock MuteAll group: %v", err)
	}
	actor, err := s.members.GetTx(ctx, tx, req.ConvId, uint64(req.Uid))
	if errors.Is(err, gorm.ErrRecordNotFound) || err == nil && actor.MemberStatus != constant.ConversationMemberActive {
		return &pb.MuteAllResp{Code: constant.GROUP_RESULT_FORBIDDEN, Msg: "不是有效群成员"}, nil
	}
	if err != nil {
		return nil, status.Errorf(codes.Internal, "lock MuteAll actor: %v", err)
	}
	if !canManage(actor, constant.ConversationAdminManageMembers) {
		return &pb.MuteAllResp{Code: constant.GROUP_RESULT_FORBIDDEN, Msg: "没有操作权限"}, nil
	}
	values := map[string]any{"updated_ts": now}
	values["permissions"] = conv.Permissions | constant.ConversationRestrictMessages
	if err := s.updateConversation(ctx, tx, req.ConvId, values); err != nil {
		return nil, status.Errorf(codes.Internal, "update mute_all: %v", err)
	}
	if err := xmysql.Commit(tx); err != nil {
		return nil, status.Errorf(codes.Internal, "commit MuteAll: %v", err)
	}
	return &pb.MuteAllResp{}, nil
}

func (s *groupService) MuteAll(ctx context.Context, req *pb.MuteAllReq) (*pb.MuteAllResp, error) {
	ticket, err := s.cache.Invalidate(ctx, "group")
	if err != nil {
		return nil, status.Errorf(codes.Unavailable, "invalidate group mute_all: %v", err)
	}
	defer s.scheduleCacheDelete(ticket)
	return s.muteAll(ctx, req)
}
