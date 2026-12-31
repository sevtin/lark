package service

import (
	"context"
	"gorm.io/gorm"
	"lark/domain/po"
	mq "lark/pkg/proto/pb_mq"
)

// recordChanges runs under the same conversation lock and transaction as the
// source write. Multiple targets of one commit share its final event watermark.
func (s *Store) recordChanges(ctx context.Context, tx *gorm.DB, head *po.MessageCommitHead, command *mq.MsgCommand, notice *mq.MsgNotification) error {
	var targets []uint64
	var owner uint64
	switch {
	case command.GetSend() != nil, command.GetForward() != nil, command.GetUpdate() != nil:
		targets = []uint64{notice.MsgSeq}
	case command.GetRecall() != nil:
		targets = []uint64{command.GetRecall().MsgSeq, notice.MsgSeq}
	case command.GetDelete() != nil:
		owner = uint64(command.GetDelete().Uid)
		targets = []uint64{command.GetDelete().MsgSeq}
		_, event, err := s.allocateSequences(ctx, head, false)
		if err != nil {
			return err
		}
		if err := s.advanceHead(ctx, tx, head, event); err != nil {
			return err
		}
	default:
		return nil
	}
	for _, seq := range targets {
		created := command.GetSend() != nil || command.GetForward() != nil || command.GetRecall() != nil && seq == notice.MsgSeq
		row := &po.MessageChange{
			ConvId:   head.ConvId,
			OwnerUid: owner,
			EventSeq: head.EventSeq,
			MsgSeq:   seq,
			Created:  created,
		}
		if err := s.Changes.CreateTx(ctx, tx, row); err != nil {
			return err
		}
	}
	return nil
}
