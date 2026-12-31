package convaccess

import (
	"context"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	dto "lark/pkg/proto/dto_msg"
)

// MaxExplicitMemberTargets 限制单次消息操作可显式指定的目标人数。
const MaxExplicitMemberTargets = 500

type MemberLookup interface {
	Find(ctx context.Context, convID uint64, uids []uint64) ([]*dto.Member, error)
}

// FindMembers 在调用方完成实时权限检查后读取显式目标。
func FindMembers(ctx context.Context, lookup MemberLookup, convID uint64, uids []uint64) ([]*dto.Member, error) {
	if len(uids) > MaxExplicitMemberTargets {
		return nil, status.Error(codes.InvalidArgument, "too many explicit member targets")
	}
	members, err := lookup.Find(ctx, convID, uids)
	if err != nil {
		return nil, status.Errorf(codes.Internal, "query explicit targets: %v", err)
	}
	return members, nil
}
