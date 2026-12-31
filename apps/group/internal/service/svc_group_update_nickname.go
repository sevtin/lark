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

func (s *groupService) updateNickname(ctx context.Context, req *pb.UpdateNicknameReq) (*pb.UpdateNicknameResp, error) {
	now := uint64(s.nowMillis())
	tx, err := xmysql.BeginTx(ctx, s.db)
	if err != nil {
		return nil, status.Errorf(codes.Internal, "begin UpdateNickname: %v", err)
	}
	defer xmysql.Rollback(tx)
	conv, err := s.conversations.LockTx(ctx, tx, req.ConvId)
	if errors.Is(err, gorm.ErrRecordNotFound) || err == nil && (conv.ConvType != constant.ConversationTypeGroup || conv.ConvStatus != constant.ConversationStatusActive) {
		return &pb.UpdateNicknameResp{Code: constant.GROUP_RESULT_NOT_FOUND, Msg: "群不存在或已解散"}, nil
	}
	if err != nil {
		return nil, status.Errorf(codes.Internal, "lock UpdateNickname group: %v", err)
	}
	actor, err := s.members.GetTx(ctx, tx, req.ConvId, uint64(req.Uid))
	if errors.Is(err, gorm.ErrRecordNotFound) || err == nil && actor.MemberStatus != constant.ConversationMemberActive {
		return &pb.UpdateNicknameResp{Code: constant.GROUP_RESULT_FORBIDDEN, Msg: "不是有效群成员"}, nil
	}
	if err != nil {
		return nil, status.Errorf(codes.Internal, "lock UpdateNickname actor: %v", err)
	}
	target, err := s.members.GetTx(ctx, tx, req.ConvId, uint64(req.Uid))
	if errors.Is(err, gorm.ErrRecordNotFound) || err == nil && target.MemberStatus != constant.ConversationMemberActive {
		return &pb.UpdateNicknameResp{Code: constant.GROUP_RESULT_NOT_FOUND, Msg: "目标成员不存在"}, nil
	}
	if err != nil {
		return nil, status.Errorf(codes.Internal, "lock target for update_nickname: %v", err)
	}
	uids := []uint64{target.MemberUid}
	if err := s.lockUsers(ctx, tx, uids, now); err != nil {
		return nil, status.Errorf(codes.Internal, "lock update_nickname lists: %v", err)
	}
	conv.MemberVer++
	values := map[string]any{"updated_ts": now, "member_ver": conv.MemberVer}
	values["alias"] = req.Nickname
	if err := s.members.UpdateTx(ctx, tx, req.ConvId, target.MemberUid, values); err != nil {
		return nil, status.Errorf(codes.Internal, "update update_nickname member: %v", err)
	}
	if err := s.projectMember(ctx, tx, req.ConvId, target, now); err != nil {
		return nil, status.Errorf(codes.Internal, "project update_nickname member: %v", err)
	}
	if err := s.updateConversation(ctx, tx, req.ConvId, map[string]any{"member_ver": conv.MemberVer, "updated_ts": now}); err != nil {
		return nil, status.Errorf(codes.Internal, "update update_nickname version: %v", err)
	}
	if err := xmysql.Commit(tx); err != nil {
		return nil, status.Errorf(codes.Internal, "commit UpdateNickname: %v", err)
	}
	return &pb.UpdateNicknameResp{}, nil
}

func (s *groupService) UpdateNickname(ctx context.Context, req *pb.UpdateNicknameReq) (*pb.UpdateNicknameResp, error) {
	ticket, err := s.cache.Invalidate(ctx, "group")
	if err != nil {
		return nil, status.Errorf(codes.Unavailable, "invalidate group update_nickname: %v", err)
	}
	defer s.scheduleCacheDelete(ticket)
	return s.updateNickname(ctx, req)
}
