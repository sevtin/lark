package service

import (
	"context"

	"gorm.io/gorm"

	"lark/domain/po"
	"lark/pkg/common/xsnowflake"
	mq "lark/pkg/proto/pb_mq"
	pb "lark/pkg/proto/pb_msg"
)

func (s *Store) pin(ctx context.Context, tx *gorm.DB, head *po.MessageCommitHead, req *pb.PinReq) (*mq.MsgNotification, error) {
	m, err := s.lockMessage(ctx, tx, req.ConvId, req.MsgSeq)
	if err != nil {
		return nil, err
	}
	_, event, err := s.allocateSequences(ctx, head, false)
	if err != nil {
		return nil, err
	}
	now := uint64(s.nowMillis())
	if err := s.Pins.CreateTx(ctx, tx, &po.MessagePin{
		PinId:       uint64(xsnowflake.NewSnowflakeID()),
		ConvId:      req.ConvId,
		MsgSeq:      req.MsgSeq,
		OperatorUid: uint64(req.Uid),
		PinnedTs:    now,
		CreatedTs:   now,
		UpdatedTs:   now,
	}); err != nil {
		return nil, err
	}
	if err := s.advanceHead(ctx, tx, head, event); err != nil {
		return nil, err
	}
	return &mq.MsgNotification{MsgSeq: req.MsgSeq, EventSeq: event, SrvMsgId: m.SrvMsgId, VisibilityScope: m.VisibilityScope}, nil
}
