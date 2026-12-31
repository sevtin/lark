package service

import (
	"context"
	"fmt"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"gorm.io/gorm"

	"lark/domain/po"
	history "lark/pkg/proto/pb_history"
	mq "lark/pkg/proto/pb_mq"
	pb "lark/pkg/proto/pb_msg"
)

func (s *Store) markRead(ctx context.Context, tx *gorm.DB, head *po.MessageCommitHead, req *pb.MarkReadReq) (*mq.MsgNotification, bool, error) {
	if req.ReadSeq > head.MsgSeq {
		return nil, false, status.Error(codes.FailedPrecondition, "已读水位超出已提交消息范围")
	}
	uid := uint64(req.Uid)
	current, err := s.Reads.ReadSeqTx(ctx, tx, req.ConvId, uid)
	if err != nil {
		return nil, false, err
	}
	if req.ReadSeq <= current {
		return &mq.MsgNotification{Uid: req.Uid, MsgSeq: current}, false, nil
	}
	base := head.TotalMsgCount
	if req.ReadSeq < head.MsgSeq {
		base, err = s.Counts.BaseTx(ctx, tx, uid, &history.MessageCountBoundary{
			ConvId: req.ConvId, Lower: req.ReadSeq,
			High: head.MsgSeq, TotalMsgCount: head.TotalMsgCount,
		})
		if err != nil {
			return nil, false, err
		}
	}
	if err := s.Reads.StoreReadTx(ctx, tx, req.ConvId, uid, req.ReadSeq, base); err != nil {
		return nil, false, err
	}
	if err := s.SyncPending.EnqueueTx(ctx, tx, uid, req.ConvId); err != nil {
		return nil, false, fmt.Errorf("enqueue read position change: %w", err)
	}
	return &mq.MsgNotification{Uid: req.Uid, MsgSeq: req.ReadSeq}, true, nil
}
