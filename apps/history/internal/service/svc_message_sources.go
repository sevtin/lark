package service

import (
	"context"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	pb "lark/pkg/proto/pb_history"
)

// maxMessageSourceConversations 限制批量读取消息源版本的会话数。
const maxMessageSourceConversations = 500

func (s *MessageQueryService) MessageSources(ctx context.Context, req *pb.MessageSourcesReq) (*pb.MessageSourcesResp, error) {
	if req == nil || req.Uid < 0 || len(req.ConvIds) > maxMessageSourceConversations {
		return nil, status.Errorf(codes.InvalidArgument, "message sources require nonnegative UID and at most %d IDs", maxMessageSourceConversations)
	}
	var err error
	var data *pb.MessageSourcesData
	if len(req.ConvIds) == 0 {
		data = new(pb.MessageSourcesData)
		data.Epoch, err = s.dependencies.State.Epoch(ctx)
	} else {
		data, err = s.dependencies.Counts.Positions(ctx, uint64(req.Uid), req.ConvIds, req.VersionsOnly)
	}
	if err != nil {
		return nil, storageError("read message sources", err)
	}
	return &pb.MessageSourcesResp{Data: data}, nil
}
