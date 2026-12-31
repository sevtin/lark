package service

import (
	"context"
	"errors"
	"fmt"

	"lark/pkg/constant"
	dto "lark/pkg/proto/dto_group"
	pb "lark/pkg/proto/pb_group"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"
	"gorm.io/gorm"
)

func (s *groupService) loadSelfDetail(ctx context.Context, req *pb.SelfDetailReq) (*pb.SelfDetailResp, error) {
	access, err := s.publicGroupAccess(ctx, req.Uid, req.ConvId)
	if err != nil {
		return nil, err
	}
	if access.Code != 0 {
		return &pb.SelfDetailResp{Code: access.Code, Msg: access.Msg}, nil
	}
	row, err := s.members.Detail(ctx, req.ConvId, uint64(req.Uid))
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return &pb.SelfDetailResp{Code: constant.GROUP_RESULT_NOT_FOUND, Msg: "成员不存在"}, nil
	}
	if err != nil {
		return nil, status.Errorf(codes.Internal, "query group self_detail: %v", err)
	}
	if row.MemberStatus != constant.ConversationMemberActive {
		return &pb.SelfDetailResp{Code: constant.GROUP_RESULT_NOT_FOUND, Msg: "成员已退出"}, nil
	}
	return &pb.SelfDetailResp{Data: row}, nil
}

func (s *groupService) SelfDetail(ctx context.Context, req *pb.SelfDetailReq) (*pb.SelfDetailResp, error) {
	access, err := s.publicGroupAccess(ctx, req.Uid, req.ConvId)
	if err != nil {
		return nil, err
	}
	if access.Code != 0 {
		return &pb.SelfDetailResp{Code: access.Code, Msg: access.Msg}, nil
	}
	key, err := proto.MarshalOptions{Deterministic: true}.Marshal(req)
	if err != nil {
		return nil, status.Errorf(codes.Internal, "encode self_detail cache key: %v", err)
	}
	resp := new(pb.SelfDetailResp)
	cacheKey := fmt.Sprintf("SelfDetail:%d:%s", access.Data.MemberVer, key)
	if err := s.cache.Read(ctx, "group", cacheKey, resp, func(loadCtx context.Context) (any, error) {
		return s.loadSelfDetail(loadCtx, req)
	}); err != nil {
		return nil, status.Errorf(codes.Internal, "query group self_detail: %v", err)
	}
	if resp.Code == 0 {
		if err := s.fillMemberDisplay(ctx, []*dto.ConversationMember{resp.GetData()}); err != nil {
			return nil, status.Errorf(codes.Internal, "query group self_detail display profiles: %v", err)
		}
	}
	return resp, nil
}
