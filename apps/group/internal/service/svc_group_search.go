package service

import (
	"context"

	"lark/apps/internal/sociallist"

	dto "lark/pkg/proto/dto_group"
	pb "lark/pkg/proto/pb_group"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"
)

// groupSearchBatchSize 限制群搜索每批读取的候选群数。
const groupSearchBatchSize = 1000

func (s *groupService) loadSearch(ctx context.Context, req *pb.SearchReq) (*pb.SearchResp, error) {
	limit := sociallist.PageSize(req.Limit)
	after := req.AfterId
	var rows []*dto.Conversation
	for len(rows) <= limit {
		ids, err := s.configs.SearchIDs(ctx, after, groupSearchBatchSize)
		if err != nil {
			return nil, status.Errorf(codes.Internal, "query public group ids: %v", err)
		}
		if len(ids) == 0 {
			break
		}
		found, err := s.conversations.Search(ctx, ids, req.Keyword, after, limit+1-len(rows))
		if err != nil {
			return nil, status.Errorf(codes.Internal, "search public groups: %v", err)
		}
		rows = append(rows, found...)
		after = ids[len(ids)-1]
		if len(ids) < groupSearchBatchSize {
			break
		}
	}
	data := &pb.SearchData{HasMore: len(rows) > limit}
	if data.HasMore {
		rows = rows[:limit]
	}
	data.Items = rows
	if len(rows) > 0 {
		data.NextId = rows[len(rows)-1].ConvId
	}
	return &pb.SearchResp{Data: data}, nil
}

func (s *groupService) Search(ctx context.Context, req *pb.SearchReq) (*pb.SearchResp, error) {
	key, err := proto.MarshalOptions{Deterministic: true}.Marshal(req)
	if err != nil {
		return nil, status.Errorf(codes.Internal, "encode search cache key: %v", err)
	}
	resp := new(pb.SearchResp)
	if err := s.cache.Read(ctx, "group", "Search:"+string(key), resp, func(loadCtx context.Context) (any, error) { return s.loadSearch(loadCtx, req) }); err != nil {
		return nil, status.Errorf(codes.Internal, "query group search: %v", err)
	}
	return resp, nil
}
