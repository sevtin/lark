package service

import (
	"context"
	"errors"
	"math"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"gorm.io/gorm"

	pb "lark/pkg/proto/pb_group"
)

// memberChangePageSize 是中继成员版本查询每页最多读取的变更条数。
const memberChangePageSize = 10_000

// ListMembers只供内部调用；成员变更必须递增版本并保留退出墓碑。
func (s *groupService) ListMembers(ctx context.Context, req *pb.ListMembersReq) (*pb.ListMembersResp, error) {
	if req.ConvId == 0 {
		return nil, status.Error(codes.InvalidArgument, "conversation is required")
	}
	_, err := s.conversations.Get(ctx, req.ConvId)
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, status.Error(codes.NotFound, "member conversation not found")
	}
	if err != nil {
		return nil, status.Errorf(codes.Internal, "query member conversation: %v", err)
	}
	version, err := s.members.LatestVersion(ctx, req.ConvId)
	if err != nil {
		return nil, status.Errorf(codes.Internal, "query member version: %v", err)
	}
	if req.ExpectedVer != nil && version != *req.ExpectedVer {
		return nil, status.Error(codes.Aborted, "member version changed during pagination")
	}
	if req.AfterVer > version {
		return nil, status.Error(codes.FailedPrecondition, "member version regressed")
	}
	if req.AfterVer == version && req.AfterUid == math.MaxUint64 {
		return &pb.ListMembersResp{Data: &pb.ListMembersData{MemberVer: version}}, nil
	}
	members, err := s.members.Changes(ctx, req.ConvId, req.AfterVer, req.AfterUid, memberChangePageSize+1)
	if err != nil {
		return nil, status.Errorf(codes.Internal, "query member changes: %v", err)
	}
	latest, err := s.members.LatestVersion(ctx, req.ConvId)
	if err != nil {
		return nil, status.Errorf(codes.Internal, "verify member version: %v", err)
	}
	if latest != version {
		return nil, status.Error(codes.Aborted, "member version changed during query")
	}
	more := len(members) > memberChangePageSize
	if more {
		members = members[:memberChangePageSize]
	}
	return &pb.ListMembersResp{Data: &pb.ListMembersData{Members: members, MemberVer: version, HasMore: more}}, nil
}
