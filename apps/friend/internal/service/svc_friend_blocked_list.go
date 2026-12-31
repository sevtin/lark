package service

import (
	"context"

	"lark/apps/internal/sociallist"

	pb "lark/pkg/proto/pb_friend"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"
)

func (s *friendService) loadBlockedList(ctx context.Context, req *pb.BlockedListReq) (*pb.BlockedListResp, error) {
	limit := sociallist.PageSize(req.Limit)
	rows, err := s.blocks.List(ctx, uint64(req.Uid), req.AfterId, limit)
	if err != nil {
		return nil, status.Errorf(codes.Internal, "query blocked_list: %v", err)
	}
	data := &pb.BlockedListData{HasMore: len(rows) > limit}
	if data.HasMore {
		rows = rows[:limit]
	}
	data.Items = rows
	if len(rows) > 0 {
		data.NextId = rows[len(rows)-1].BlockId
	}
	ids := make([]int64, 0, len(rows))
	for _, row := range rows {
		ids = append(ids, int64(row.BlockedUid))
	}
	if len(ids) > 0 {
		profiles, err := s.profiles.FindDisplay(ctx, ids)
		if err != nil {
			return nil, status.Errorf(codes.Internal, "read blocked user display profiles: %v", err)
		}
		byUID := make(map[int64]int, len(rows))
		for index, row := range rows {
			byUID[int64(row.BlockedUid)] = index
		}
		for _, profile := range profiles {
			if index, ok := byUID[profile.Uid]; ok {
				rows[index].Nickname = profile.Nickname
				rows[index].AvatarSmall = profile.AvatarSmall
			}
		}
	}
	return &pb.BlockedListResp{Data: data}, nil
}

func (s *friendService) BlockedList(ctx context.Context, req *pb.BlockedListReq) (*pb.BlockedListResp, error) {
	key, err := proto.MarshalOptions{Deterministic: true}.Marshal(req)
	if err != nil {
		return nil, status.Errorf(codes.Internal, "encode blocked_list cache key: %v", err)
	}
	resp := new(pb.BlockedListResp)
	if err := s.cache.Read(ctx, "friend", "BlockedList:"+string(key), resp, func(loadCtx context.Context) (any, error) { return s.loadBlockedList(loadCtx, req) }); err != nil {
		return nil, status.Errorf(codes.Internal, "query friend blocked_list: %v", err)
	}
	return resp, nil
}
