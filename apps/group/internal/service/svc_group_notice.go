package service

import (
	"context"
	"errors"

	dto "lark/pkg/proto/dto_group"
	pb "lark/pkg/proto/pb_group"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"
	"gorm.io/gorm"
)

func (s *groupService) loadNotice(ctx context.Context, req *pb.NoticeReq) (*pb.NoticeResp, error) {
	access, err := s.publicGroupAccess(ctx, req.Uid, req.ConvId)
	if err != nil {
		return nil, err
	}
	if access.Code != 0 {
		return &pb.NoticeResp{Code: access.Code, Msg: access.Msg}, nil
	}
	row, err := s.notices.Get(ctx, req.ConvId)
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return &pb.NoticeResp{Data: &dto.GroupNotice{ConvId: req.ConvId}}, nil
	}
	if err != nil {
		return nil, status.Errorf(codes.Internal, "query group notice: %v", err)
	}
	return &pb.NoticeResp{Data: row}, nil
}

func (s *groupService) Notice(ctx context.Context, req *pb.NoticeReq) (*pb.NoticeResp, error) {
	access, err := s.publicGroupAccess(ctx, req.Uid, req.ConvId)
	if err != nil {
		return nil, err
	}
	if access.Code != 0 {
		return &pb.NoticeResp{Code: access.Code, Msg: access.Msg}, nil
	}
	key, err := proto.MarshalOptions{Deterministic: true}.Marshal(req)
	if err != nil {
		return nil, status.Errorf(codes.Internal, "encode notice cache key: %v", err)
	}
	resp := new(pb.NoticeResp)
	if err := s.cache.Read(ctx, "group", "Notice:"+string(key), resp, func(loadCtx context.Context) (any, error) { return s.loadNotice(loadCtx, req) }); err != nil {
		return nil, status.Errorf(codes.Internal, "query group notice: %v", err)
	}
	return resp, nil
}
