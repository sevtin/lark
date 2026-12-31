package service

import (
	"context"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	pb "lark/pkg/proto/pb_history"
)

// maxMessageChangeRows 限制消息同步候选单次读取的行数。
const maxMessageChangeRows = 500

func (s *MessageQueryService) MessageSyncChanges(ctx context.Context, req *pb.MessageSyncChangesReq) (*pb.MessageSyncChangesResp, error) {
	if req == nil || req.Uid <= 0 || req.Limit == 0 || req.Limit > maxMessageChangeRows {
		return nil, status.Error(codes.InvalidArgument, "invalid bounded message changes query")
	}
	rows, err := s.dependencies.Changes.Page(ctx, uint64(req.Uid), req.After, req.Through, req.Revision, req.ConvId, req.Owner, int(req.Limit))
	if err != nil {
		return nil, storageError("read message sync changes", err)
	}
	return &pb.MessageSyncChangesResp{Data: rows}, nil
}
