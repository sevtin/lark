package service

import (
	"context"
	"errors"

	"lark/pkg/constant"
	pb "lark/pkg/proto/pb_group"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"
	"gorm.io/gorm"
)

func (s *groupService) loadConfig(ctx context.Context, req *pb.ConfigReq) (*pb.ConfigResp, error) {
	access, err := s.publicGroupAccess(ctx, req.Uid, req.ConvId)
	if err != nil {
		return nil, err
	}
	if access.Code != 0 {
		return &pb.ConfigResp{Code: access.Code, Msg: access.Msg}, nil
	}
	row, err := s.configs.Get(ctx, req.ConvId)
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return &pb.ConfigResp{Code: constant.GROUP_RESULT_NOT_FOUND, Msg: "配置不存在"}, nil
	}
	if err != nil {
		return nil, status.Errorf(codes.Internal, "query group config: %v", err)
	}
	return &pb.ConfigResp{Data: row}, nil
}

func (s *groupService) Config(ctx context.Context, req *pb.ConfigReq) (*pb.ConfigResp, error) {
	access, err := s.publicGroupAccess(ctx, req.Uid, req.ConvId)
	if err != nil {
		return nil, err
	}
	if access.Code != 0 {
		return &pb.ConfigResp{Code: access.Code, Msg: access.Msg}, nil
	}
	key, err := proto.MarshalOptions{Deterministic: true}.Marshal(req)
	if err != nil {
		return nil, status.Errorf(codes.Internal, "encode config cache key: %v", err)
	}
	resp := new(pb.ConfigResp)
	if err := s.cache.Read(ctx, "group", "Config:"+string(key), resp, func(loadCtx context.Context) (any, error) { return s.loadConfig(loadCtx, req) }); err != nil {
		return nil, status.Errorf(codes.Internal, "query group config: %v", err)
	}
	return resp, nil
}
