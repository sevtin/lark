package service

import (
	"context"
	"errors"

	"github.com/bytedance/sonic"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"gorm.io/gorm"

	"lark/domain/po"
	"lark/pkg/constant"
	pb "lark/pkg/proto/pb_group"
)

func (s *groupService) MemberTaskStatus(ctx context.Context, req *pb.MemberTaskStatusReq) (*pb.MemberTaskStatusResp, error) {
	actor, err := s.members.Get(ctx, req.ConvId, uint64(req.Uid))
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return &pb.MemberTaskStatusResp{Code: constant.GROUP_RESULT_FORBIDDEN, Msg: "不是有效群成员"}, nil
	}
	if err != nil {
		return nil, status.Errorf(codes.Internal, "query creation progress membership: %v", err)
	}
	if actor.Role != constant.ConversationRoleOwner && req.TaskId == 0 {
		return &pb.MemberTaskStatusResp{Code: constant.GROUP_RESULT_FORBIDDEN, Msg: "仅群主可查询成员任务进度"}, nil
	}
	operator := uint64(0)
	if actor.Role != constant.ConversationRoleOwner {
		operator = uint64(req.Uid)
	}
	rows, err := s.memberBatches.List(ctx, req.ConvId, req.TaskId, operator)
	if err != nil {
		return nil, status.Errorf(codes.Internal, "query group creation batches: %v", err)
	}
	if actor.Role != constant.ConversationRoleOwner && len(rows) == 0 {
		return &pb.MemberTaskStatusResp{Code: constant.GROUP_RESULT_FORBIDDEN, Msg: "不能查询其他人的成员任务"}, nil
	}
	data := &pb.MemberTaskStatusData{}
	for _, row := range rows {
		switch row.Status {
		case po.GroupMemberBatchPending:
			data.PendingCount += row.MemberCount
		case po.GroupMemberBatchCompleted:
			var skipped []uint64
			if row.FailedMemberUids != nil {
				if err := sonic.UnmarshalString(*row.FailedMemberUids, &skipped); err != nil {
					return nil, status.Errorf(codes.Internal, "decode skipped creation members: %v", err)
				}
			}
			data.SucceededCount += row.MemberCount - uint32(len(skipped))
			data.FailedCount += uint32(len(skipped))
			data.FailedMemberUids = append(data.FailedMemberUids, skipped...)
		case po.GroupMemberBatchFailed:
			data.FailedCount += row.MemberCount
			var uids []uint64
			if err := sonic.UnmarshalString(row.MemberUids, &uids); err != nil {
				return nil, status.Errorf(codes.Internal, "decode failed creation batch: %v", err)
			}
			data.FailedMemberUids = append(data.FailedMemberUids, uids...)
		}
	}
	return &pb.MemberTaskStatusResp{Data: data}, nil
}
