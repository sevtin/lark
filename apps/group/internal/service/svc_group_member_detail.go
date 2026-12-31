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

func (s *groupService) loadMemberDetail(ctx context.Context, req *pb.MemberDetailReq) (*pb.MemberDetailResp, error) {
	access, err := s.publicGroupAccess(ctx, req.Uid, req.ConvId)
	if err != nil {
		return nil, err
	}
	if access.Code != 0 {
		return &pb.MemberDetailResp{Code: access.Code, Msg: access.Msg}, nil
	}
	row, err := s.members.Detail(ctx, req.ConvId, req.TargetUid)
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return &pb.MemberDetailResp{Code: constant.GROUP_RESULT_NOT_FOUND, Msg: "成员不存在"}, nil
	}
	if err != nil {
		return nil, status.Errorf(codes.Internal, "query group member_detail: %v", err)
	}
	if row.MemberStatus != constant.ConversationMemberActive {
		return &pb.MemberDetailResp{Code: constant.GROUP_RESULT_NOT_FOUND, Msg: "成员已退出"}, nil
	}
	return &pb.MemberDetailResp{Data: row}, nil
}

func (s *groupService) MemberDetail(ctx context.Context, req *pb.MemberDetailReq) (*pb.MemberDetailResp, error) {
	access, err := s.publicGroupAccess(ctx, req.Uid, req.ConvId)
	if err != nil {
		return nil, err
	}
	if access.Code != 0 {
		return &pb.MemberDetailResp{Code: access.Code, Msg: access.Msg}, nil
	}
	key, err := proto.MarshalOptions{Deterministic: true}.Marshal(req)
	if err != nil {
		return nil, status.Errorf(codes.Internal, "encode member_detail cache key: %v", err)
	}
	resp := new(pb.MemberDetailResp)
	cacheKey := fmt.Sprintf("MemberDetail:%d:%s", access.Data.MemberVer, key)
	if err := s.cache.Read(ctx, "group", cacheKey, resp, func(loadCtx context.Context) (any, error) {
		return s.loadMemberDetail(loadCtx, req)
	}); err != nil {
		return nil, status.Errorf(codes.Internal, "query group member_detail: %v", err)
	}
	if resp.Code == 0 {
		if err := s.fillMemberDisplay(ctx, []*dto.ConversationMember{resp.GetData()}); err != nil {
			return nil, status.Errorf(codes.Internal, "query group member_detail display profiles: %v", err)
		}
	}
	return resp, nil
}
