package service

import (
	"context"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	pb "lark/pkg/proto/pb_history"
)

// MessageCountBases 仅处理成员历史边界已越过已读位置的会话。
func (s *MessageQueryService) MessageCountBases(ctx context.Context, req *pb.MessageCountBasesReq) (*pb.MessageCountBasesResp, error) {
	if req == nil || req.Uid <= 0 || len(req.Boundaries) > maxMessageSourceConversations {
		return nil, status.Error(codes.InvalidArgument, "invalid message count boundaries")
	}
	for _, b := range req.Boundaries {
		if b == nil || b.ConvId == 0 || b.Lower >= b.High || b.TotalMsgCount < 0 {
			return nil, status.Error(codes.InvalidArgument, "invalid message count position")
		}
	}
	bases, err := s.dependencies.Counts.Bases(ctx, uint64(req.Uid), req.Boundaries)
	if err != nil {
		return nil, storageError("read member count bases", err)
	}
	return &pb.MessageCountBasesResp{Data: bases}, nil
}
