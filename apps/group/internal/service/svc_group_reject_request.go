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

func (s *groupService) rejectRequest(ctx context.Context, req *pb.RejectRequestReq) (*pb.RejectRequestResp, error) {
	now := uint64(s.nowMillis())
	tx, err := xmysql.BeginTx(ctx, s.db)
	if err != nil {
		return nil, status.Errorf(codes.Internal, "begin RejectRequest: %v", err)
	}
	defer xmysql.Rollback(tx)
	conv, err := s.conversations.LockTx(ctx, tx, req.ConvId)
	if errors.Is(err, gorm.ErrRecordNotFound) || err == nil && (conv.ConvType != constant.ConversationTypeGroup || conv.ConvStatus != constant.ConversationStatusActive) {
		return &pb.RejectRequestResp{Code: constant.GROUP_RESULT_NOT_FOUND, Msg: "群不存在或已解散"}, nil
	}
	if err != nil {
		return nil, status.Errorf(codes.Internal, "lock RejectRequest group: %v", err)
	}
	actor, err := s.members.GetTx(ctx, tx, req.ConvId, uint64(req.Uid))
	if errors.Is(err, gorm.ErrRecordNotFound) || err == nil && actor.MemberStatus != constant.ConversationMemberActive {
		return &pb.RejectRequestResp{Code: constant.GROUP_RESULT_FORBIDDEN, Msg: "不是有效群成员"}, nil
	}
	if err != nil {
		return nil, status.Errorf(codes.Internal, "lock RejectRequest actor: %v", err)
	}
	if !canManage(actor, constant.ConversationAdminInvite) {
		return &pb.RejectRequestResp{Code: constant.GROUP_RESULT_FORBIDDEN, Msg: "没有操作权限"}, nil
	}
	row, err := s.requests.GetTx(ctx, tx, req.ConvId, req.RequestId)
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return &pb.RejectRequestResp{Code: constant.GROUP_RESULT_NOT_FOUND, Msg: "申请不存在"}, nil
	}
	if err != nil {
		return nil, status.Errorf(codes.Internal, "lock group application: %v", err)
	}
	if row.Status != constant.SocialRequestPending {
		return &pb.RejectRequestResp{Code: constant.GROUP_RESULT_CONFLICT, Msg: "申请已处理"}, nil
	}
	if row.ExpiresTs > 0 && row.ExpiresTs <= now {
		if err := s.requests.UpdateTx(ctx, tx, req.ConvId, req.RequestId, map[string]any{"status": constant.SocialRequestExpired, "handled_ts": now, "updated_ts": now}); err != nil {
			return nil, status.Errorf(codes.Internal, "expire group application: %v", err)
		}
		if err := xmysql.Commit(tx); err != nil {
			return nil, status.Errorf(codes.Internal, "commit application expiration: %v", err)
		}
		return &pb.RejectRequestResp{Code: constant.GROUP_RESULT_CONFLICT, Msg: "申请已过期"}, nil
	}
	if err := s.requests.UpdateTx(ctx, tx, req.ConvId, req.RequestId, map[string]any{"status": constant.SocialRequestRejected, "handler_uid": req.Uid, "handle_msg": req.HandleMsg, "handled_ts": now, "updated_ts": now}); err != nil {
		return nil, status.Errorf(codes.Internal, "handle group application: %v", err)
	}
	if err := xmysql.Commit(tx); err != nil {
		return nil, status.Errorf(codes.Internal, "commit RejectRequest: %v", err)
	}
	return &pb.RejectRequestResp{}, nil
}

func (s *groupService) RejectRequest(ctx context.Context, req *pb.RejectRequestReq) (*pb.RejectRequestResp, error) {
	ticket, err := s.cache.Invalidate(ctx, "group")
	if err != nil {
		return nil, status.Errorf(codes.Unavailable, "invalidate group reject_request: %v", err)
	}
	defer s.scheduleCacheDelete(ticket)
	return s.rejectRequest(ctx, req)
}
