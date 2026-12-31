package service

import (
	"context"
	"fmt"

	"github.com/bytedance/sonic"
	"gorm.io/gorm"

	"lark/domain/po"
	"lark/pkg/common/xsnowflake"
	pb "lark/pkg/proto/pb_group"
)

// memberTaskBatchSize 限制每个异步成员任务批次处理的目标人数。
const memberTaskBatchSize = 500

func (s *groupService) enqueueMemberTask(ctx context.Context, tx *gorm.DB, convID uint64, operator uint64, baseVer uint64, operation uint32, uids []uint64, now uint64) (*pb.MemberTaskAcceptedData, error) {
	if len(uids) == 0 {
		return &pb.MemberTaskAcceptedData{}, nil
	}
	taskID := uint64(xsnowflake.NewSnowflakeID())
	batches := make([]*po.GroupMemberBatch, 0, (len(uids)+memberTaskBatchSize-1)/memberTaskBatchSize)
	for start := 0; start < len(uids); start += memberTaskBatchSize {
		batch := sortedUIDs(uids[start:min(start+memberTaskBatchSize, len(uids))])
		payload, err := sonic.MarshalString(batch)
		if err != nil {
			return nil, fmt.Errorf("encode group member batch: %w", err)
		}
		batches = append(batches, &po.GroupMemberBatch{
			BatchId:       uint64(xsnowflake.NewSnowflakeID()),
			ConvId:        convID,
			OperatorUid:   operator,
			BaseMemberVer: baseVer,
			Operation:     operation,
			TaskId:        taskID,
			MemberUids:    payload,
			MemberCount:   uint32(len(batch)),
			CreatedTs:     now,
		})
	}
	if err := s.memberBatches.CreateManyTx(ctx, tx, batches); err != nil {
		return nil, fmt.Errorf("persist group member tasks: %w", err)
	}
	return &pb.MemberTaskAcceptedData{TaskId: taskID, QueuedMemberCount: uint32(len(uids))}, nil
}
