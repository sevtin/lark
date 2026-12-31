package service

import (
	"context"
	"errors"
	"fmt"

	"lark/pkg/constant"
	pb "lark/pkg/proto/pb_group"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"
	"gorm.io/gorm"
)

func (s *groupService) loadDetail(ctx context.Context, req *pb.DetailReq) (*pb.DetailResp, error) {
	access, err := s.publicGroupAccess(ctx, req.Uid, req.ConvId)
	if err != nil {
		return nil, err
	}
	if access.Code != 0 {
		return &pb.DetailResp{Code: access.Code, Msg: access.Msg}, nil
	}
	row, err := s.conversations.Detail(ctx, req.ConvId)
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return &pb.DetailResp{Code: constant.GROUP_RESULT_NOT_FOUND, Msg: "群不存在"}, nil
	}
	if err != nil {
		return nil, status.Errorf(codes.Internal, "query group detail: %v", err)
	}
	return &pb.DetailResp{Data: row}, nil
}

func (s *groupService) Detail(ctx context.Context, req *pb.DetailReq) (*pb.DetailResp, error) {
	access, err := s.publicGroupAccess(ctx, req.Uid, req.ConvId)
	if err != nil {
		return nil, err
	}
	if access.Code != 0 {
		return &pb.DetailResp{Code: access.Code, Msg: access.Msg}, nil
	}
	key, err := proto.MarshalOptions{Deterministic: true}.Marshal(req)
	if err != nil {
		return nil, status.Errorf(codes.Internal, "encode detail cache key: %v", err)
	}
	resp := new(pb.DetailResp)
	cacheKey := fmt.Sprintf("Detail:%d:%s", access.Data.MemberVer, key)
	if err := s.cache.Read(ctx, "group", cacheKey, resp, func(loadCtx context.Context) (any, error) {
		return s.loadDetail(loadCtx, req)
	}); err != nil {
		return nil, status.Errorf(codes.Internal, "query group detail: %v", err)
	}
	return resp, nil
}
