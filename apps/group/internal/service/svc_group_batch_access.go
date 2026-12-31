package service

import (
	"context"

	"golang.org/x/sync/errgroup"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"lark/pkg/msgforward"
	dto "lark/pkg/proto/dto_msg"
	pb "lark/pkg/proto/pb_group"
)

// BatchAccess 只返回请求类型匹配且本人为有效成员的会话；发送规则由msgpolicy判断。
func (s *groupService) BatchAccess(ctx context.Context, req *pb.BatchAccessReq) (*pb.BatchAccessResp, error) {
	if req == nil || req.Uid <= 0 || (req.ConvType != 2 && req.ConvType != 3) || len(req.ConvIds) == 0 || len(req.ConvIds) > msgforward.BatchSize {
		return nil, status.Error(codes.InvalidArgument, "invalid batch group access request")
	}
	var conversations, members []*dto.Access
	jobs, queryCtx := errgroup.WithContext(ctx)
	jobs.Go(func() error {
		var err error
		conversations, err = s.conversations.FindAccess(queryCtx, req.ConvIds)
		return err
	})
	jobs.Go(func() error {
		var err error
		members, err = s.members.FindAccess(queryCtx, req.ConvIds, uint64(req.Uid))
		return err
	})
	if err := jobs.Wait(); err != nil {
		return nil, status.Errorf(codes.Internal, "batch group access: %v", err)
	}
	byID := make(map[uint64]*dto.Access, len(members))
	for _, m := range members {
		byID[m.ConvId] = m
	}
	resp := &pb.BatchAccessResp{}
	for _, conv := range conversations {
		member := byID[conv.ConvId]
		if conv.ConvType != req.ConvType || member == nil || member.MemberUid != uint64(req.Uid) {
			continue
		}
		conv.MemberUid = member.MemberUid
		conv.Role = member.Role
		conv.AdminRights = member.AdminRights
		conv.BannedRights = member.BannedRights
		conv.BannedUntilTs = member.BannedUntilTs
		conv.MinVisibleSeq = member.MinVisibleSeq
		conv.MemberClearSeq = member.MemberClearSeq
		conv.Alias = member.Alias
		conv.JoinVer = member.JoinVer
		resp.Data = append(resp.Data, conv)
	}
	return resp, nil
}
