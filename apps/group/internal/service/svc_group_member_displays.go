package service

import (
	"context"
	"math"
	"slices"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"lark/apps/internal/convaccess"
	dto "lark/pkg/proto/dto_group"
	pb "lark/pkg/proto/pb_group"
)

// MemberDisplays由已完成业务可见性校验的内部服务调用，不授予成员资格。
func (s *groupService) MemberDisplays(ctx context.Context, req *pb.MemberDisplaysReq) (*pb.MemberDisplaysResp, error) {
	if req.GetConvId() == 0 || len(req.GetMemberUids()) > convaccess.MaxExplicitMemberTargets {
		return nil, status.Error(codes.InvalidArgument, "invalid explicit member display query")
	}
	ids := slices.Clone(req.MemberUids)
	slices.Sort(ids)
	ids = slices.Compact(ids)
	for _, uid := range ids {
		if uid == 0 || uid > math.MaxInt64 {
			return nil, status.Error(codes.InvalidArgument, "invalid member display uid")
		}
	}
	aliases, err := s.members.FindDisplays(ctx, req.ConvId, ids)
	if err != nil {
		return nil, status.Errorf(codes.Internal, "read member display aliases: %v", err)
	}
	byID := make(map[uint64]*dto.MemberSearchItem, len(aliases))
	for _, member := range aliases {
		byID[member.MemberUid] = member
	}
	profileIDs := make([]int64, len(ids))
	for i, uid := range ids {
		profileIDs[i] = int64(uid)
	}
	profiles, err := s.profiles.FindDisplay(ctx, profileIDs)
	if err != nil {
		return nil, status.Errorf(codes.Internal, "read member display profiles: %v", err)
	}
	for _, profile := range profiles {
		uid := uint64(profile.Uid)
		item := byID[uid]
		if item == nil {
			item = &dto.MemberSearchItem{MemberUid: uid}
			byID[uid] = item
		}
		item.Nickname, item.AvatarSmall = profile.Nickname, profile.AvatarSmall
	}
	data := make([]*dto.MemberSearchItem, 0, len(ids))
	for _, uid := range ids {
		if item := byID[uid]; item != nil {
			data = append(data, item)
		}
	}
	return &pb.MemberDisplaysResp{Data: data}, nil
}
