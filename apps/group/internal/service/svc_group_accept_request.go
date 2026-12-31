package service

import (
	"context"
	"errors"

	"lark/pkg/common/xmysql"
	"lark/pkg/constant"
	pb "lark/pkg/proto/pb_group"
	msgpb "lark/pkg/proto/pb_msg"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"gorm.io/gorm"
)

func (s *groupService) acceptRequest(ctx context.Context, req *pb.AcceptRequestReq) (*pb.AcceptRequestResp, error) {
	now := uint64(s.nowMillis())
	tx, err := xmysql.BeginTx(ctx, s.db)
	if err != nil {
		return nil, status.Errorf(codes.Internal, "begin AcceptRequest: %v", err)
	}
	defer xmysql.Rollback(tx)
	conv, err := s.conversations.LockTx(ctx, tx, req.ConvId)
	if errors.Is(err, gorm.ErrRecordNotFound) || err == nil && (conv.ConvType != constant.ConversationTypeGroup || conv.ConvStatus != constant.ConversationStatusActive) {
		return &pb.AcceptRequestResp{Code: constant.GROUP_RESULT_NOT_FOUND, Msg: "群不存在或已解散"}, nil
	}
	if err != nil {
		return nil, status.Errorf(codes.Internal, "lock AcceptRequest group: %v", err)
	}
	actor, err := s.members.GetTx(ctx, tx, req.ConvId, uint64(req.Uid))
	if errors.Is(err, gorm.ErrRecordNotFound) || err == nil && actor.MemberStatus != constant.ConversationMemberActive {
		return &pb.AcceptRequestResp{Code: constant.GROUP_RESULT_FORBIDDEN, Msg: "不是有效群成员"}, nil
	}
	if err != nil {
		return nil, status.Errorf(codes.Internal, "lock AcceptRequest actor: %v", err)
	}
	if !canManage(actor, constant.ConversationAdminInvite) {
		return &pb.AcceptRequestResp{Code: constant.GROUP_RESULT_FORBIDDEN, Msg: "没有操作权限"}, nil
	}
	row, err := s.requests.GetTx(ctx, tx, req.ConvId, req.RequestId)
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return &pb.AcceptRequestResp{Code: constant.GROUP_RESULT_NOT_FOUND, Msg: "申请不存在"}, nil
	}
	if err != nil {
		return nil, status.Errorf(codes.Internal, "lock group application: %v", err)
	}
	if row.Status != constant.SocialRequestPending {
		return &pb.AcceptRequestResp{Code: constant.GROUP_RESULT_CONFLICT, Msg: "申请已处理"}, nil
	}
	if row.ExpiresTs > 0 && row.ExpiresTs <= now {
		if err := s.requests.UpdateTx(ctx, tx, req.ConvId, req.RequestId, map[string]any{"status": constant.SocialRequestExpired, "handled_ts": now, "updated_ts": now}); err != nil {
			return nil, status.Errorf(codes.Internal, "expire group application: %v", err)
		}
		if err := xmysql.Commit(tx); err != nil {
			return nil, status.Errorf(codes.Internal, "commit application expiration: %v", err)
		}
		return &pb.AcceptRequestResp{Code: constant.GROUP_RESULT_CONFLICT, Msg: "申请已过期"}, nil
	}
	cfg, err := s.configs.GetTx(ctx, tx, req.ConvId)
	if err != nil {
		return nil, status.Errorf(codes.Internal, "query approval configuration: %v", err)
	}
	member, err := s.members.GetTx(ctx, tx, req.ConvId, row.ApplicantUid)
	if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, status.Errorf(codes.Internal, "check applicant membership: %v", err)
	}
	if member != nil && member.MemberStatus == constant.ConversationMemberBanned {
		return &pb.AcceptRequestResp{Code: constant.GROUP_RESULT_FORBIDDEN, Msg: "禁止加入"}, nil
	}
	if (member == nil || member.MemberStatus != constant.ConversationMemberActive) && conv.MemberCount >= cfg.MemberLimit {
		return &pb.AcceptRequestResp{Code: constant.GROUP_RESULT_CONFLICT, Msg: "超过成员上限"}, nil
	}
	exist, err := s.usersExist(ctx, []uint64{row.ApplicantUid})
	if err != nil {
		return nil, status.Errorf(codes.Unavailable, "check applicant user: %v", err)
	}
	if !exist {
		return &pb.AcceptRequestResp{Code: constant.GROUP_RESULT_NOT_FOUND, Msg: "用户不存在"}, nil
	}
	if err := s.lockUsers(ctx, tx, []uint64{row.ApplicantUid}, now); err != nil {
		return nil, status.Errorf(codes.Internal, "lock approved user list: %v", err)
	}
	previousVersion := conv.MemberVer
	if err := s.joinMember(ctx, tx, conv, row.ApplicantUid, uint64(req.Uid), 4, cfg, now); err != nil {
		return nil, status.Errorf(codes.Internal, "join approved member: %v", err)
	}
	if err := s.requests.UpdateTx(ctx, tx, req.ConvId, req.RequestId, map[string]any{"status": constant.SocialRequestAccepted, "handler_uid": req.Uid, "handle_msg": req.HandleMsg, "handled_ts": now, "updated_ts": now}); err != nil {
		return nil, status.Errorf(codes.Internal, "handle group application: %v", err)
	}
	if err := xmysql.Commit(tx); err != nil {
		return nil, status.Errorf(codes.Internal, "commit AcceptRequest: %v", err)
	}
	if conv.MemberVer != previousVersion {
		s.relationTips.Send(ctx, conv.ConvId, conv.ConvType, conv.MemberVer, msgpb.MsgOperation_MSG_OPERATION_GROUP_MEMBER_JOINED, row.ApplicantUid, nil, now)
	}
	return &pb.AcceptRequestResp{}, nil
}

func (s *groupService) AcceptRequest(ctx context.Context, req *pb.AcceptRequestReq) (*pb.AcceptRequestResp, error) {
	ticket, err := s.cache.Invalidate(ctx, "group")
	if err != nil {
		return nil, status.Errorf(codes.Unavailable, "invalidate group accept_request: %v", err)
	}
	defer s.scheduleCacheDelete(ticket)
	return s.acceptRequest(ctx, req)
}
