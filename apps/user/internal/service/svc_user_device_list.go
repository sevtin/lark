package service

import (
	"context"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	pb "lark/pkg/proto/pb_user"
)

func (s *userService) DeviceList(ctx context.Context, req *pb.DeviceListReq) (*pb.DeviceListResp, error) {
	list, err := s.sessionRepo.List(ctx, req.Uid, s.nowMillis())
	if err != nil {
		return nil, status.Errorf(codes.Internal, "query active login devices: %v", err)
	}
	for _, device := range list {
		device.Current = device.SessionId == req.SessionId
	}
	return &pb.DeviceListResp{Msg: "成功", Data: &pb.DeviceListData{Devices: list}}, nil
}
