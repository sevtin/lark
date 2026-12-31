package service

import (
	"context"
	"strconv"

	pb "lark/pkg/proto/pb_conversation"
)

func (s *conversationService) Details(ctx context.Context, req *pb.DetailsReq) (*pb.DetailsResp, error) {
	items, err := s.listItems(ctx, req.Uid, req.ConvIds)
	if err != nil {
		return nil, queryError("read requested conversation IDs", err)
	}
	data := &pb.DetailsData{Items: []*pb.ConversationItem{}}
	for i, item := range items {
		if item != nil {
			data.Items = append(data.Items, item)
		} else {
			data.RemovedIds = append(data.RemovedIds, strconv.FormatUint(req.ConvIds[i], 10))
		}
	}
	return &pb.DetailsResp{Data: data}, nil
}
