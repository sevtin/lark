package service

import (
	"context"
	"errors"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"gorm.io/gorm"

	"lark/pkg/constant"
	pb "lark/pkg/proto/pb_group"
)

func (s *groupService) Access(ctx context.Context, req *pb.AccessReq) (*pb.AccessResp, error) {
	resp := new(pb.AccessResp)
	if req.Uid <= 0 || req.ConvId == 0 {
		return nil, status.Error(codes.InvalidArgument, "trusted identity and conversation are required")
	}
	conv, err := s.conversations.Get(ctx, req.ConvId)
	if errors.Is(err, gorm.ErrRecordNotFound) {
		resp.Code = constant.MSG_RESULT_NOT_FOUND
		resp.Msg = "会话不存在"
		return resp, nil
	}
	if err != nil {
		return nil, status.Errorf(codes.Internal, "query conversation: %v", err)
	}
	if (conv.ConvType != constant.ConversationTypeGroup && conv.ConvType != constant.ConversationTypeChannel) || req.ConvType != conv.ConvType {
		resp.Code = constant.MSG_RESULT_INVALID_ARGUMENT
		resp.Msg = "会话类型不属于当前服务"
		return resp, nil
	}
	member, err := s.members.Get(ctx, req.ConvId, uint64(req.Uid))
	if errors.Is(err, gorm.ErrRecordNotFound) {
		resp.Code = constant.MSG_RESULT_PERMISSION_DENIED
		resp.Msg = "不是有效会话成员"
		return resp, nil
	}
	if err != nil {
		return nil, status.Errorf(codes.Internal, "query member permissions: %v", err)
	}
	conv.JoinVer = member.JoinVer
	conv.MemberUid = member.MemberUid
	conv.Role = member.Role
	conv.AdminRights = member.AdminRights
	conv.BannedRights = member.BannedRights
	conv.BannedUntilTs = member.BannedUntilTs
	conv.MinVisibleSeq = member.MinVisibleSeq
	conv.MemberClearSeq = member.MemberClearSeq
	conv.Alias = member.Alias
	if req.IncludeMentionAll && conv.ConvType == constant.ConversationTypeGroup {
		allowed, err := s.mentionAllAllowed(ctx, req.ConvId, member.Role)
		if err != nil {
			return nil, status.Errorf(codes.Internal, "check mention-all permission: %v", err)
		}
		conv.CanMentionAll = allowed
	}
	resp.Data = conv
	return resp, nil
}

// publicGroupAccess checks live membership and maps access results for public group queries.
// Cache loaders call it again before reading data because they run in a separate context.
func (s *groupService) publicGroupAccess(ctx context.Context, uid int64, convID uint64) (*pb.AccessResp, error) {
	access, err := s.Access(ctx, &pb.AccessReq{Uid: uid, ConvId: convID, ConvType: constant.ConversationTypeGroup})
	if err != nil {
		return nil, err
	}
	switch access.Code {
	case 0:
		return access, nil
	case constant.MSG_RESULT_NOT_FOUND, constant.MSG_RESULT_INVALID_ARGUMENT:
		return &pb.AccessResp{Code: constant.GROUP_RESULT_NOT_FOUND, Msg: access.Msg}, nil
	default:
		return &pb.AccessResp{Code: constant.GROUP_RESULT_FORBIDDEN, Msg: access.Msg}, nil
	}
}
