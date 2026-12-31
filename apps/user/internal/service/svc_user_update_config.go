package service

import (
	"context"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	pb "lark/pkg/proto/pb_user"
)

func (s *userService) UpdateConfig(ctx context.Context, req *pb.UpdateConfigReq) (*pb.UpdateConfigResp, error) {
	now := s.nowMillis()
	values := make(map[string]any)
	if req.FriendPolicy != nil {
		values["friend_policy"] = *req.FriendPolicy
	}
	if req.AllowPhoneSearch != nil {
		values["allow_phone_search"] = *req.AllowPhoneSearch
	}
	if req.AllowAccountIdSearch != nil {
		values["allow_account_id_search"] = *req.AllowAccountIdSearch
	}
	if req.NotifyEnabled != nil {
		values["notify_enabled"] = *req.NotifyEnabled
	}
	if req.NotifyPreview != nil {
		values["notify_preview"] = *req.NotifyPreview
	}
	if len(values) != 0 {
		values["updated_ts"] = now
		if err := s.configRepo.Update(ctx, req.Uid, values); err != nil {
			return nil, status.Errorf(codes.Internal, "update user config fields: %v", err)
		}
	}
	return &pb.UpdateConfigResp{Msg: "成功", Data: &pb.Empty{}}, nil
}
