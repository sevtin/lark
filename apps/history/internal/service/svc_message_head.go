package service

import (
	"context"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	pb "lark/pkg/proto/pb_history"
)

func (s *MessageQueryService) MessageHead(ctx context.Context, req *pb.MessageHeadReq) (*pb.MessageHeadResp, error) {
	if req == nil || req.ConvId == 0 {
		return nil, status.Error(codes.InvalidArgument, "message head requires a conversation")
	}
	seq, err := s.dependencies.Heads.CommittedSeq(ctx, req.ConvId)
	if err != nil {
		return nil, storageError("read committed message sequence", err)
	}
	return &pb.MessageHeadResp{Data: &pb.MessageHeadData{MsgSeq: seq}}, nil
}
