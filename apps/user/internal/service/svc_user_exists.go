package service

import (
	"context"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	pb "lark/pkg/proto/pb_user"
)

// Exists is an internal bounded query; it exposes no account or profile fields.
// maxExistenceQueryUsers 限制账号存在性 RPC 单次可查询的 UID 数。
const maxExistenceQueryUsers = 1000

func (s *userService) Exists(ctx context.Context, req *pb.ExistsReq) (*pb.ExistsResp, error) {
	if req == nil || len(req.Uids) == 0 || len(req.Uids) > maxExistenceQueryUsers {
		return nil, status.Errorf(codes.InvalidArgument, "expected 1 to %d user IDs", maxExistenceQueryUsers)
	}
	seen := make(map[uint64]struct{}, len(req.Uids))
	for _, uid := range req.Uids {
		if uid == 0 {
			return nil, status.Error(codes.InvalidArgument, "user IDs must be positive")
		}
		if _, exists := seen[uid]; exists {
			return nil, status.Error(codes.InvalidArgument, "duplicate user ID")
		}
		seen[uid] = struct{}{}
	}
	count, err := s.accountRepo.CountActive(ctx, req.Uids)
	if err != nil {
		return nil, status.Errorf(codes.Internal, "check active user accounts: %v", err)
	}
	return &pb.ExistsResp{Data: &pb.ExistsData{AllExist: count == int64(len(req.Uids))}}, nil
}
