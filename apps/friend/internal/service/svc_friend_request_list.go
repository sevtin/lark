package service

import (
	"context"

	"lark/apps/internal/sociallist"

	dto "lark/pkg/proto/dto_friend"
	pb "lark/pkg/proto/pb_friend"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

func (s *friendService) loadRequestList(ctx context.Context, req *pb.RequestListReq) (*pb.RequestListResp, error) {
	limit := sociallist.PageSize(req.Limit)
	var rows []*dto.FriendRequest
	var err error
	if req.Pending {
		rows, err = s.requests.ListPending(ctx, uint64(req.Uid), req.Sent, req.AfterId, limit, uint64(s.nowMillis()))
	} else {
		rows, err = s.requests.List(ctx, uint64(req.Uid), req.Sent, req.AfterId, limit)
	}

	if err != nil {
		return nil, status.Errorf(codes.Internal, "query request_list: %v", err)
	}
	data := &pb.RequestListData{HasMore: len(rows) > limit}
	if data.HasMore {
		rows = rows[:limit]
	}
	if err := s.fillRequestDisplay(ctx, rows, req.Sent); err != nil {
		return nil, status.Errorf(codes.Internal, "query request_list display: %v", err)
	}
	data.Items = rows
	if len(rows) > 0 {
		data.NextId = rows[len(rows)-1].RequestId
	}
	return &pb.RequestListResp{Data: data}, nil
}

// fillRequestDisplay 按页批量读取对方公开资料，同一用户的多条申请复用一次查询。
func (s *friendService) fillRequestDisplay(ctx context.Context, rows []*dto.FriendRequest, sent bool) error {
	if len(rows) == 0 {
		return nil
	}
	ids := make([]int64, 0, len(rows))
	byUID := make(map[int64][]*dto.FriendRequest, len(rows))
	for _, row := range rows {
		uid := int64(row.SenderUid)
		if sent {
			uid = int64(row.ReceiverUid)
		}
		if _, exists := byUID[uid]; !exists {
			ids = append(ids, uid)
		}
		byUID[uid] = append(byUID[uid], row)
	}
	profiles, err := s.profiles.FindDisplay(ctx, ids)
	if err != nil {
		return err
	}
	for _, profile := range profiles {
		for _, row := range byUID[profile.Uid] {
			row.Nickname = profile.Nickname
			row.AvatarSmall = profile.AvatarSmall
		}
	}
	return nil
}

func (s *friendService) RequestList(ctx context.Context, req *pb.RequestListReq) (*pb.RequestListResp, error) {
	return s.loadRequestList(ctx, req)
}
