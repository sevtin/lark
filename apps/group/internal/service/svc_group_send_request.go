package service

import (
	"context"
	"errors"
	event "lark/pkg/proto/pb_event"
	"log/slog"
	"time"

	"lark/domain/po"
	"lark/pkg/common/xmysql"
	"lark/pkg/common/xsnowflake"
	"lark/pkg/constant"
	dto "lark/pkg/proto/dto_group"
	pb "lark/pkg/proto/pb_group"
	msgpb "lark/pkg/proto/pb_msg"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"gorm.io/gorm"
)

// requestValidity 是待审批申请的有效期。
const requestValidity = 7 * 24 * time.Hour

func (s *groupService) sendRequest(ctx context.Context, req *pb.SendRequestReq) (*pb.SendRequestResp, error) {
	now := uint64(s.nowMillis())
	tx, err := xmysql.BeginTx(ctx, s.db)
	if err != nil {
		return nil, status.Errorf(codes.Internal, "begin SendRequest: %v", err)
	}
	defer xmysql.Rollback(tx)
	conv, err := s.conversations.LockTx(ctx, tx, req.ConvId)
	if errors.Is(err, gorm.ErrRecordNotFound) || err == nil && (conv.ConvType != constant.ConversationTypeGroup || conv.ConvStatus != constant.ConversationStatusActive) {
		return &pb.SendRequestResp{Code: constant.GROUP_RESULT_NOT_FOUND, Msg: "群不存在或已解散"}, nil
	}
	if err != nil {
		return nil, status.Errorf(codes.Internal, "lock SendRequest group: %v", err)
	}
	cfg, err := s.configs.GetTx(ctx, tx, req.ConvId)
	if err != nil {
		return nil, status.Errorf(codes.Internal, "query join policy: %v", err)
	}
	if cfg.JoinPolicy == constant.GroupJoinPolicyInviteOnly {
		return &pb.SendRequestResp{Code: constant.GROUP_RESULT_FORBIDDEN, Msg: "此群仅允许邀请加入"}, nil
	}
	uid := uint64(req.Uid)
	member, err := s.members.GetTx(ctx, tx, req.ConvId, uid)
	if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, status.Errorf(codes.Internal, "check join membership: %v", err)
	}
	if member != nil && member.MemberStatus == constant.ConversationMemberActive {
		return &pb.SendRequestResp{Code: constant.GROUP_RESULT_CONFLICT, Msg: "已在群中"}, nil
	}
	if member != nil && member.MemberStatus == constant.ConversationMemberBanned {
		return &pb.SendRequestResp{Code: constant.GROUP_RESULT_FORBIDDEN, Msg: "禁止加入"}, nil
	}
	if conv.MemberCount >= cfg.MemberLimit {
		return &pb.SendRequestResp{Code: constant.GROUP_RESULT_CONFLICT, Msg: "群人数已满"}, nil
	}
	pending, err := s.requests.PendingTx(ctx, tx, req.ConvId, uid, now)
	if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, status.Errorf(codes.Internal, "check pending group application: %v", err)
	}
	if pending != nil {
		if err := xmysql.Commit(tx); err != nil {
			return nil, status.Errorf(codes.Internal, "commit pending group application: %v", err)
		}
		return &pb.SendRequestResp{Data: pending}, nil
	}
	row := &po.GroupRequest{
		RequestId:    uint64(xsnowflake.NewSnowflakeID()),
		ConvId:       req.ConvId,
		ApplicantUid: uid,
		RequestMsg:   req.RequestMsg,
		ExpiresTs:    now + uint64(requestValidity.Milliseconds()),
		CreatedTs:    now,
		UpdatedTs:    now,
	}
	if cfg.JoinPolicy == constant.GroupJoinPolicyOpen {
		if err := s.lockUsers(ctx, tx, []uint64{uid}, now); err != nil {
			return nil, status.Errorf(codes.Internal, "lock joining user: %v", err)
		}
		if err := s.joinMember(ctx, tx, conv, uid, 0, 3, cfg, now); err != nil {
			return nil, status.Errorf(codes.Internal, "direct join group: %v", err)
		}
		row.Status = constant.SocialRequestAccepted
		row.HandledTs = now
	}
	var reviewers []uint64
	if row.Status == constant.SocialRequestPending {
		reviewers, err = s.members.ApprovalUIDsTx(ctx, tx, req.ConvId)
		if err != nil {
			return nil, status.Errorf(codes.Internal, "query group reviewers: %v", err)
		}
	}
	if err := s.requests.CreateTx(ctx, tx, row); err != nil {
		return nil, status.Errorf(codes.Internal, "create group request: %v", err)
	}
	if err := xmysql.Commit(tx); err != nil {
		return nil, status.Errorf(codes.Internal, "commit SendRequest: %v", err)
	}
	if row.Status == constant.SocialRequestAccepted {
		s.relationTips.Send(ctx, conv.ConvId, conv.ConvType, conv.MemberVer, msgpb.MsgOperation_MSG_OPERATION_GROUP_MEMBER_JOINED, uid, nil, now)
	}
	if row.Status == constant.SocialRequestPending && len(reviewers) > 0 {
		body := &event.GroupRequestEvent{
			RequestId:    row.RequestId,
			ConvId:       row.ConvId,
			ApplicantUid: uid,
			RequestMsg:   row.RequestMsg,
			Status:       row.Status,
			CreatedTs:    now,
			UpdatedTs:    now,
		}
		if err := s.events.Send(ctx, reviewers, uid, event.EventType_EVENT_TYPE_GROUP_REQUEST, body); err != nil {
			slog.Error("publish group request event", "request_id", row.RequestId, "error", err)
		}
	}
	return &pb.SendRequestResp{Data: &dto.GroupRequest{
		RequestId:    row.RequestId,
		ConvId:       req.ConvId,
		ApplicantUid: uid,
		RequestMsg:   req.RequestMsg,
		Status:       row.Status,
		ExpiresTs:    row.ExpiresTs,
		CreatedTs:    now,
		UpdatedTs:    now,
		HandledTs:    row.HandledTs,
	}}, nil
}

func (s *groupService) SendRequest(ctx context.Context, req *pb.SendRequestReq) (*pb.SendRequestResp, error) {
	ticket, err := s.cache.Invalidate(ctx, "group")
	if err != nil {
		return nil, status.Errorf(codes.Unavailable, "invalidate group send_request: %v", err)
	}
	defer s.scheduleCacheDelete(ticket)
	return s.sendRequest(ctx, req)
}
