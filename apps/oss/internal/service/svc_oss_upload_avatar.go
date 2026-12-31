package service

import (
	"context"

	"lark/pkg/proto/pb_oss"
)

func (s *OSSService) UploadAvatar(ctx context.Context, req *pb_oss.UploadReq) (*pb_oss.UploadResp, error) {
	return s.upload(ctx, req, pb_oss.MaxAvatarBytes, true)
}
