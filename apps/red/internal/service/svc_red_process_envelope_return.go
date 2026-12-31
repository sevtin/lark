package service

import (
	"context"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	pb "lark/pkg/proto/pb_red"
)

func (s *redService) ProcessEnvelopeReturn(ctx context.Context, req *pb.ProcessEnvelopeReturnReq) (*pb.ProcessEnvelopeReturnResp, error) {
	if req.GetEnvelopeId() == 0 {
		return nil, status.Error(codes.InvalidArgument, "missing envelope ID")
	}
	outcome, _, err := s.returnEnvelope(ctx, req.EnvelopeId)
	if err != nil {
		return nil, storageFailure("process envelope return", err)
	}
	return &pb.ProcessEnvelopeReturnResp{Data: &pb.ReturnResultData{Outcome: outcome}}, nil
}
