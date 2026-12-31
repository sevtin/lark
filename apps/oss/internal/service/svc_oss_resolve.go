package service

import (
	"context"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"lark/pkg/common/xlog"
	"lark/pkg/proto/pb_oss"
)

func (s *OSSService) Resolve(ctx context.Context, req *pb_oss.ResolveReq) (*pb_oss.ResolveResp, error) {
	if err := ctx.Err(); err != nil {
		return nil, status.FromContextError(err).Err()
	}
	id := req.GetResourceId()
	found, err := s.storage.Exists(id)
	if err != nil {
		xlog.Errorf("open local resource: %v", err)
		return nil, status.Error(codes.Internal, "open local resource failed")
	}
	if !found {
		return &pb_oss.ResolveResp{Code: 404, Msg: "资源不存在"}, nil
	}
	return &pb_oss.ResolveResp{Msg: "success", Data: &pb_oss.ResolveData{Url: s.storage.URL(id)}}, nil
}
