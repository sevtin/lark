package service

import (
	"context"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	pb "lark/pkg/proto/pb_history"
)

// maxMessageBodyPositions 限制内部正文查询单次可读取的消息位置数。
const maxMessageBodyPositions = 500

func (s *MessageQueryService) MessageBodies(ctx context.Context, req *pb.MessageBodiesReq) (*pb.MessageBodiesResp, error) {
	if req.GetUid() <= 0 {
		return nil, status.Error(codes.InvalidArgument, "trusted viewer uid is required")
	}
	if len(req.Positions) > maxMessageBodyPositions {
		return nil, status.Errorf(codes.InvalidArgument, "message bodies accept at most %d positions", maxMessageBodyPositions)
	}
	positions := make(map[uint64]uint64, len(req.Positions))
	for _, position := range req.Positions {
		if position == nil || position.ConvId == 0 || position.MsgSeq == 0 || positions[position.ConvId] != 0 {
			return nil, status.Error(codes.InvalidArgument, "invalid or duplicate message position")
		}
		positions[position.ConvId] = position.MsgSeq
	}
	rows, err := s.dependencies.Messages.FindListMessages(ctx, uint64(req.Uid), positions)
	if err != nil {
		return nil, storageError("read message bodies", err)
	}
	return &pb.MessageBodiesResp{Data: rows}, nil
}
