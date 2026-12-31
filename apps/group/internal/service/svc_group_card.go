package service

import (
	"context"
	"errors"

	"golang.org/x/sync/errgroup"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"gorm.io/gorm"
	"lark/pkg/constant"
	dto "lark/pkg/proto/dto_group"
	pb "lark/pkg/proto/pb_group"
)

// Card只开放名片基础资料；私有成员资料仍由各入口实时鉴权。
func (s *groupService) Card(ctx context.Context, req *pb.CardReq) (*pb.CardResp, error) {
	if req.GetUid() <= 0 || req.ConvId == 0 {
		return nil, status.Error(codes.InvalidArgument, "trusted identity and group are required")
	}
	group, err := s.conversations.GroupCard(ctx, req.ConvId)
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return &pb.CardResp{Code: constant.GROUP_RESULT_NOT_FOUND, Msg: "群不存在"}, nil
	}
	if err != nil {
		return nil, status.Errorf(codes.Internal, "read group card: %v", err)
	}
	data := &pb.CardData{Group: group}
	if group.ConvStatus != constant.ConversationStatusActive {
		data.JoinHint = "群聊已解散"
		return &pb.CardResp{Data: data}, nil
	}
	member, err := s.members.CardMembership(ctx, req.ConvId, uint64(req.Uid))
	if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, status.Errorf(codes.Internal, "read card membership: %v", err)
	}
	if member != nil && member.MemberStatus == constant.ConversationMemberActive {
		data.IsMember = true
		data.Role = member.Role
		data.AdminRights = member.AdminRights
		return &pb.CardResp{Data: data}, nil
	}
	if member != nil && member.MemberStatus == constant.ConversationMemberBanned {
		data.JoinHint = "当前无法加入此群"
		return &pb.CardResp{Data: data}, nil
	}
	var cfg *dto.GroupConfig
	g, readCtx := errgroup.WithContext(ctx)
	g.Go(func() error { var e error; cfg, e = s.configs.Get(readCtx, req.ConvId); return e })
	g.Go(func() error {
		var e error
		data.RequestPending, e = s.requests.HasPending(readCtx, req.ConvId, uint64(req.Uid), uint64(s.nowMillis()))
		return e
	})
	if err := g.Wait(); err != nil {
		return nil, status.Errorf(codes.Internal, "read card join policy: %v", err)
	}
	data.JoinPolicy = cfg.JoinPolicy
	switch {
	case data.RequestPending:
		data.JoinHint = "申请已发送，等待管理员审核"
	case cfg.JoinPolicy == constant.GroupJoinPolicyInviteOnly:
		data.JoinHint = "此群仅限邀请加入，请联系群成员"
	case group.MemberCount >= cfg.MemberLimit:
		data.JoinHint = "群成员人数已满"
	default:
		data.CanJoin = true
		if cfg.JoinPolicy == constant.GroupJoinPolicyApproval {
			data.JoinHint = "需要群主或有权限的管理员审核"
		}
	}
	return &pb.CardResp{Data: data}, nil
}
