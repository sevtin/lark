package service

import (
	"context"

	"lark/pkg/proto/pb_oss"
)

func (s *OSSService) UploadFile(ctx context.Context, req *pb_oss.UploadReq) (*pb_oss.UploadResp, error) {
	return s.upload(ctx, req, pb_oss.MaxFileBytes, false)
}
