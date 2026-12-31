package service

import (
	"context"
	"fmt"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"slices"

	"github.com/bytedance/sonic"
	"gorm.io/gorm"

	"lark/domain/po"
	"lark/pkg/common/xsnowflake"
	"lark/pkg/msgpolicy"
	mq "lark/pkg/proto/pb_mq"
	pb "lark/pkg/proto/pb_msg"
)

func (s *Store) recall(ctx context.Context, tx *gorm.DB, head *po.MessageCommitHead, req *pb.RecallReq) (*mq.MsgNotification, error) {
	m, err := s.lockMessage(ctx, tx, req.ConvId, req.MsgSeq)
	if err != nil {
		return nil, err
	}
	if msgpolicy.IsFunding(m.MsgType) {
		return nil, status.Error(codes.FailedPrecondition, "资金消息不能撤回")
	}
	if !msgpolicy.RequiresAudience(m.ConvType, m.VisibilityScope) {
		m.VisibilityScope = msgpolicy.VisibilityAllMembers
	}
	_, event, err := s.allocateSequences(ctx, head, false)
	if err != nil {
		return nil, err
	}
	now := uint64(s.nowMillis())
	if err := s.Messages.UpdateTx(ctx, tx, req.ConvId, req.MsgSeq, map[string]any{"status": 1, "body": "", "updated_ts": now, "change_seq": event}); err != nil {
		return nil, err
	}
	var rules []*po.MessageUserRule
	if m.VisibilityScope == msgpolicy.VisibilitySelectedMembers || m.UnreadMode == msgpolicy.UnreadSelectedVisible {
		rules, err = s.Rules.ListTx(ctx, tx, m.ConvId, m.MsgSeq)
		if err != nil {
			return nil, err
		}
	}
	if m.UnreadMode != msgpolicy.UnreadNone {
		if err := s.recallCount(ctx, tx, head, m, rules); err != nil {
			return nil, err
		}
	}
	if err := s.advanceHead(ctx, tx, head, event); err != nil {
		return nil, err
	}
	seq, noticeEvent, err := s.allocateSequences(ctx, head, true)
	if err != nil {
		return nil, err
	}
	id := uint64(xsnowflake.NewSnowflakeID())
	body, err := sonic.MarshalString(&pb.OperationTipMsg{Operation: pb.MsgOperation_MSG_OPERATION_RECALL, RefSeq: req.MsgSeq, OperatorUid: uint64(req.Uid)})
	if err != nil {
		return nil, err
	}
	notice := &po.Message{
		ConvId:          req.ConvId,
		ConvType:        m.ConvType,
		SenderUid:       m.SenderUid,
		ReceiverUid:     m.ReceiverUid,
		MsgSeq:          seq,
		SrvMsgId:        id,
		Source:          2,
		MsgType:         uint32(pb.MsgType_MSG_TYPE_OPERATION_TIP),
		Body:            body,
		VisibilityScope: m.VisibilityScope,
		UnreadMode:      msgpolicy.UnreadNone,
		SrvTs:           now,
		RefSeq:          req.MsgSeq,
		ChangeSeq:       noticeEvent,
	}
	if err := s.Messages.CreateTx(ctx, tx, notice); err != nil {
		return nil, err
	}
	audiences := []uint64{0}
	if m.VisibilityScope == msgpolicy.VisibilitySelectedMembers {
		audiences = make([]uint64, 0, len(rules))
		for _, rule := range rules {
			audiences = append(audiences, rule.Uid)
		}
		slices.Sort(audiences)
		noticeRules := make([]po.MessageUserRule, 0, len(audiences))
		for _, uid := range audiences {
			noticeRules = append(noticeRules, po.MessageUserRule{ConvId: req.ConvId, MsgSeq: seq, Uid: uid})
		}
		if err := s.Rules.CreateManyTx(ctx, tx, noticeRules); err != nil {
			return nil, err
		}

		if err := s.Reads.ReplaceRecalledPreviewTx(ctx, tx, req.ConvId, audiences, req.MsgSeq, seq, now); err != nil {
			return nil, err
		}
	} else if head.PreviewMsgSeq == req.MsgSeq {
		head.PreviewMsgSeq, head.PreviewSrvTs = seq, now
	}
	head.MsgSeq = seq
	if err := s.advanceHead(ctx, tx, head, noticeEvent); err != nil {
		return nil, err
	}
	return &mq.MsgNotification{MsgSeq: seq, RefSeq: req.MsgSeq, EventSeq: noticeEvent, SrvMsgId: id, VisibilityScope: m.VisibilityScope, VisibleUids: audiences}, nil
}

func (s *Store) recallCount(ctx context.Context, tx *gorm.DB, head *po.MessageCommitHead, m *pb.Message, rules []*po.MessageUserRule) error {
	if m.UnreadMode == msgpolicy.UnreadAllVisible && !msgpolicy.RequiresAudience(m.ConvType, m.VisibilityScope) {
		if head.TotalMsgCount <= 0 {
			return fmt.Errorf("missing public count for recall")
		}
		head.TotalMsgCount--
		return nil
	}
	deleted, err := s.Deletes.DeletedUsersTx(ctx, tx, m.ConvId, m.MsgSeq)
	if err != nil {
		return err
	}
	hidden := make(map[uint64]bool, len(deleted))
	for _, uid := range deleted {
		hidden[uid] = true
	}
	targets := make([]uint64, 0, len(rules))
	for _, rule := range rules {
		if !hidden[rule.Uid] && msgpolicy.CountsUnread(m.UnreadMode, m.SenderUid, rule.Uid, rule.IsUnreadTarget != 0) {
			targets = append(targets, rule.Uid)
		}
	}
	return s.Reads.RecallTargetsTx(ctx, tx, m.ConvId, m.MsgSeq, targets)
}
