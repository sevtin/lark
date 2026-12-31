package service

import (
	"context"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"gorm.io/gorm"

	"lark/domain/po"
	"lark/pkg/msgpolicy"
	mq "lark/pkg/proto/pb_mq"
	pb "lark/pkg/proto/pb_msg"
)

func (s *Store) update(ctx context.Context, tx *gorm.DB, head *po.MessageCommitHead, req *pb.UpdateReq) (*mq.MsgNotification, error) {
	m, err := s.lockMessage(ctx, tx, req.ConvId, req.MsgSeq)
	if err != nil {
		return nil, err
	}
	if msgpolicy.IsFunding(m.MsgType) {
		return nil, status.Error(codes.FailedPrecondition, "资金消息不能编辑")
	}
	if m.ChangeSeq != req.ExpectedChangeSeq {
		return nil, status.Error(codes.FailedPrecondition, "消息版本已变化")
	}
	_, event, err := s.allocateSequences(ctx, head, false)
	if err != nil {
		return nil, err
	}
	if err := s.Messages.UpdateTx(ctx, tx, req.ConvId, req.MsgSeq, map[string]any{"body": req.Body, "updated_ts": uint64(s.nowMillis()), "change_seq": event}); err != nil {
		return nil, err
	}
	if err := s.advanceHead(ctx, tx, head, event); err != nil {
		return nil, err
	}
	return &mq.MsgNotification{MsgSeq: req.MsgSeq, EventSeq: event, SrvMsgId: m.SrvMsgId, VisibilityScope: m.VisibilityScope}, nil
}
