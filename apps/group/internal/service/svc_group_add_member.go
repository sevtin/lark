package service

import (
	"context"
	"errors"

	"lark/domain/po"
	"lark/pkg/common/xmysql"
	"lark/pkg/constant"
	pb "lark/pkg/proto/pb_group"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"gorm.io/gorm"
)

func (s *groupService) addMember(ctx context.Context, req *pb.AddMemberReq) (*pb.AddMemberResp, error) {
	tx, err := xmysql.BeginTx(ctx, s.db)
	if err != nil {
		return nil, status.Errorf(codes.Internal, "begin AddMember: %v", err)
	}
	defer xmysql.Rollback(tx)
	conv, err := s.conversations.LockTx(ctx, tx, req.ConvId)
	if errors.Is(err, gorm.ErrRecordNotFound) || err == nil && (conv.ConvType != constant.ConversationTypeGroup || conv.ConvStatus != constant.ConversationStatusActive) {
		return &pb.AddMemberResp{Code: constant.GROUP_RESULT_NOT_FOUND, Msg: "群不存在或已解散"}, nil
	}
	if err != nil {
		return nil, status.Errorf(codes.Internal, "lock AddMember group: %v", err)
	}
	actor, err := s.members.GetTx(ctx, tx, req.ConvId, uint64(req.Uid))
	if errors.Is(err, gorm.ErrRecordNotFound) || err == nil && actor.MemberStatus != constant.ConversationMemberActive {
		return &pb.AddMemberResp{Code: constant.GROUP_RESULT_FORBIDDEN, Msg: "不是有效群成员"}, nil
	}
	if err != nil {
		return nil, status.Errorf(codes.Internal, "lock AddMember actor: %v", err)
	}
	cfg, err := s.configs.GetTx(ctx, tx, req.ConvId)
	if err != nil {
		return nil, status.Errorf(codes.Internal, "query invitation config: %v", err)
	}
	now := uint64(s.nowMillis())
	if !canInviteMembers(actor, conv, cfg, now) {
		return &pb.AddMemberResp{Code: constant.GROUP_RESULT_FORBIDDEN, Msg: "没有邀请权限"}, nil
	}
	task, err := s.enqueueMemberTask(ctx, tx, req.ConvId, uint64(req.Uid), conv.MemberVer, po.GroupMemberBatchAdditionalInvite, req.MemberUids, now)
	if err != nil {
		return nil, status.Errorf(codes.Internal, "persist added group member tasks: %v", err)
	}
	if err := xmysql.Commit(tx); err != nil {
		return nil, status.Errorf(codes.Internal, "commit AddMember: %v", err)
	}
	return &pb.AddMemberResp{Data: task}, nil
}

func (s *groupService) AddMember(ctx context.Context, req *pb.AddMemberReq) (*pb.AddMemberResp, error) {
	ticket, err := s.cache.Invalidate(ctx, "group")
	if err != nil {
		return nil, status.Errorf(codes.Unavailable, "invalidate group add_member: %v", err)
	}
	defer s.scheduleCacheDelete(ticket)
	return s.addMember(ctx, req)
}
