package service

import (
	"context"

	"gorm.io/gorm"

	"lark/domain/po"
	"lark/pkg/msgpolicy"
	mq "lark/pkg/proto/pb_mq"
	pb "lark/pkg/proto/pb_msg"
)

func (s *Store) deleteMessage(ctx context.Context, tx *gorm.DB, head *po.MessageCommitHead, req *pb.DeleteReq) (*mq.MsgNotification, error) {
	m, err := s.lockMessage(ctx, tx, req.ConvId, req.MsgSeq)
	if err != nil {
		return nil, err
	}
	inserted, err := s.Deletes.CreateTx(ctx, tx, &po.MessageUserDelete{
		ConvId:    req.ConvId,
		Uid:       uint64(req.Uid),
		MsgSeq:    req.MsgSeq,
		CreatedTs: uint64(s.nowMillis()),
	})
	if err != nil {
		return nil, err
	}
	if !inserted {
		return &mq.MsgNotification{Uid: req.Uid, MsgSeq: req.MsgSeq, SrvMsgId: m.SrvMsgId}, nil
	}
	uid := uint64(req.Uid)
	count := false
	if m.SenderUid != uid && m.UnreadMode != msgpolicy.UnreadNone {
		count = !msgpolicy.RequiresAudience(m.ConvType, m.VisibilityScope) && m.UnreadMode == msgpolicy.UnreadAllVisible
		if !count {
			inAudience, targeted, err := s.Rules.UnreadTargetTx(ctx, tx, req.ConvId, req.MsgSeq, uid)
			if err != nil {
				return nil, err
			}
			count = inAudience && msgpolicy.CountsUnread(m.UnreadMode, m.SenderUid, uid, targeted)
		}
	}
	if err := s.Reads.RecordDeleteTx(ctx, tx, req.ConvId, uid, req.MsgSeq, count); err != nil {
		return nil, err
	}
	return &mq.MsgNotification{Uid: req.Uid, MsgSeq: req.MsgSeq, SrvMsgId: m.SrvMsgId}, nil
}
