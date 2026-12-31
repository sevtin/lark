package service

import (
	"context"

	pb "lark/pkg/proto/pb_history"
)

func (s *MessageQueryService) MessageSyncPosition(ctx context.Context, _ *pb.MessageSyncPositionReq) (*pb.MessageSyncPositionResp, error) {
	position, err := s.dependencies.Clock.Read(ctx)
	if err != nil {
		return nil, storageError("read message sync position", err)
	}
	return &pb.MessageSyncPositionResp{Data: position}, nil
}
