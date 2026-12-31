package service

import (
	"context"

	"lark/domain/po"
	"lark/pkg/common/xmysql"
	"lark/pkg/common/xsnowflake"
	"lark/pkg/constant"
	dto "lark/pkg/proto/dto_group"
	pb "lark/pkg/proto/pb_group"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

func (s *groupService) create(ctx context.Context, req *pb.CreateReq) (*pb.CreateResp, error) {
	uids := append([]uint64{uint64(req.Uid)}, req.MemberUids...)
	seen := map[uint64]bool{}
	for _, uid := range uids {
		if seen[uid] {
			return &pb.CreateResp{Code: constant.GROUP_RESULT_CONFLICT, Msg: "成员重复"}, nil
		}
		seen[uid] = true
	}
	exist, err := s.usersExist(ctx, []uint64{uint64(req.Uid)})
	if err != nil {
		return nil, status.Errorf(codes.Unavailable, "check initial members: %v", err)
	}
	if !exist {
		return &pb.CreateResp{Code: constant.GROUP_RESULT_NOT_FOUND, Msg: "成员用户不存在"}, nil
	}
	now := uint64(s.nowMillis())
	tx, err := xmysql.BeginTx(ctx, s.db)
	if err != nil {
		return nil, status.Errorf(codes.Internal, "begin create group: %v", err)
	}
	defer xmysql.Rollback(tx)
	conv := &po.Conversation{
		CreatorUid:  uint64(req.Uid),
		ConvType:    constant.ConversationTypeGroup,
		ConvName:    req.ConvName,
		Avatar:      req.Avatar,
		About:       req.About,
		MemberCount: 1,
		MemberVer:   1,
		CreatedTs:   now,
		UpdatedTs:   now,
	}
	if err := s.conversations.CreateTx(ctx, tx, conv); err != nil {
		return nil, status.Errorf(codes.Internal, "create group conversation: %v", err)
	}
	id := conv.ConvId
	if err := s.configs.CreateTx(ctx, tx, &po.GroupConfig{
		ConfigId:      uint64(xsnowflake.NewSnowflakeID()),
		ConvId:        id,
		JoinPolicy:    constant.GroupJoinPolicyApproval,
		SearchEnabled: defaultGroupSearchEnabled,
		MemberLimit:   defaultGroupMemberLimit,
		CreatedTs:     now,
		UpdatedTs:     now,
	}); err != nil {
		return nil, status.Errorf(codes.Internal, "create group configuration: %v", err)
	}
	owner := &po.ConversationMember{
		ConvId:    id,
		MemberUid: uint64(req.Uid),
		Role:      constant.ConversationRoleOwner,
		JoinVer:   1,
		JoinedTs:  now,
		MemberVer: 1,
		CreatedTs: now,
		UpdatedTs: now,
	}
	if err := s.writeMembers(ctx, tx, id, []*po.ConversationMember{owner}, now); err != nil {
		return nil, status.Errorf(codes.Internal, "create group owner: %v", err)
	}
	task, err := s.enqueueMemberTask(ctx, tx, id, uint64(req.Uid), 1, po.GroupMemberBatchInitialInvite, req.MemberUids, now)
	if err != nil {
		return nil, status.Errorf(codes.Internal, "persist initial group member tasks: %v", err)
	}
	if err := xmysql.Commit(tx); err != nil {
		return nil, status.Errorf(codes.Internal, "commit create group: %v", err)
	}
	created := &dto.Conversation{
		ConvId:      id,
		CreatorUid:  uint64(req.Uid),
		ConvType:    constant.ConversationTypeGroup,
		ConvName:    req.ConvName,
		Avatar:      req.Avatar,
		About:       req.About,
		MemberCount: conv.MemberCount,
		MemberVer:   conv.MemberVer,
		CreatedTs:   now,
		UpdatedTs:   now,
	}
	return &pb.CreateResp{Data: &pb.CreateData{
		TaskId:            task.TaskId,
		QueuedMemberCount: task.QueuedMemberCount,
		Conversation:      created,
	}}, nil
}

// defaultGroupMemberLimit 是建群时设置的默认成员人数上限。
const defaultGroupMemberLimit = 300_000

// defaultGroupSearchEnabled 使新建群默认允许按名称或会话ID搜索。
const defaultGroupSearchEnabled uint32 = 1

func (s *groupService) Create(ctx context.Context, req *pb.CreateReq) (*pb.CreateResp, error) {
	ticket, err := s.cache.Invalidate(ctx, "group")
	if err != nil {
		return nil, status.Errorf(codes.Unavailable, "invalidate group create: %v", err)
	}
	defer s.scheduleCacheDelete(ticket)
	return s.create(ctx, req)
}
