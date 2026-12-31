package service

import (
	"context"

	"fmt"
	"lark/apps/internal/sociallist"

	pb "lark/pkg/proto/pb_group"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"
)

func (s *groupService) loadMemberList(ctx context.Context, req *pb.MemberListReq) (*pb.MemberListResp, error) {
	access, err := s.publicGroupAccess(ctx, req.Uid, req.ConvId)
	if err != nil {
		return nil, err
	}
	if access.Code != 0 {
		return &pb.MemberListResp{Code: access.Code, Msg: access.Msg}, nil
	}
	limit := sociallist.PageSize(req.Limit)
	rows, err := s.members.List(ctx, req.ConvId, req.AfterId, limit)
	if err != nil {
		return nil, status.Errorf(codes.Internal, "query group member_list: %v", err)
	}
	data := &pb.MemberListData{HasMore: len(rows) > limit}
	if data.HasMore {
		rows = rows[:limit]
	}
	data.Items = rows
	if len(rows) > 0 {
		data.NextId = rows[len(rows)-1].MemberUid
	}
	return &pb.MemberListResp{Data: data}, nil
}

func (s *groupService) MemberList(ctx context.Context, req *pb.MemberListReq) (*pb.MemberListResp, error) {
	access, err := s.publicGroupAccess(ctx, req.Uid, req.ConvId)
	if err != nil {
		return nil, err
	}
	if access.Code != 0 {
		return &pb.MemberListResp{Code: access.Code, Msg: access.Msg}, nil
	}
	key, err := proto.MarshalOptions{Deterministic: true}.Marshal(req)
	if err != nil {
		return nil, status.Errorf(codes.Internal, "encode member_list cache key: %v", err)
	}
	resp := new(pb.MemberListResp)
	cacheKey := fmt.Sprintf("MemberList:%d:%s", access.Data.MemberVer, key)
	if err := s.cache.Read(ctx, "group", cacheKey, resp, func(loadCtx context.Context) (any, error) {
		return s.loadMemberList(loadCtx, req)
	}); err != nil {
		return nil, status.Errorf(codes.Internal, "query group member_list: %v", err)
	}
	if resp.Code == 0 {
		if err := s.fillMemberDisplay(ctx, resp.GetData().GetItems()); err != nil {
			return nil, status.Errorf(codes.Internal, "query group member_list display profiles: %v", err)
		}
	}
	return resp, nil
}
