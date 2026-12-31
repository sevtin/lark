package service

import (
	"context"
	"fmt"
	"log/slog"
	"strconv"
	"time"

	"gorm.io/gorm"

	"lark/domain/po"
	"lark/pkg/msgpolicy"
)

func (s *Store) allocateSequences(ctx context.Context, head *po.MessageCommitHead, newMessage bool) (uint64, uint64, error) {
	id := strconv.FormatUint(head.ConvId, 10)
	started := time.Now()
	event, err := s.Sequences.Events.NextAfter(ctx, id, int64(head.EventSeq))
	if err != nil {
		return 0, 0, fmt.Errorf("allocate message event sequence: %w", err)
	}
	eventAllocatedAt := time.Now()
	seq := head.MsgSeq
	if newMessage {
		value, err := s.Sequences.Messages.NextAfter(ctx, id, int64(head.MsgSeq))
		if err != nil {
			return 0, 0, fmt.Errorf("allocate message sequence: %w", err)
		}
		seq = uint64(value)
	}
	slog.DebugContext(ctx, "message sequences allocated", "new_message", newMessage,
		"event_duration", eventAllocatedAt.Sub(started), "total_duration", time.Since(started))
	return seq, uint64(event), nil
}

// 公共消息增加共享总数，并同步抵消发送者自己的增量。
// 定向消息只降低实际接收者的基线，不改变其他成员的差值。
func (s *Store) appendMessageState(ctx context.Context, tx *gorm.DB, head *po.MessageCommitHead, m *po.Message, rules []po.MessageUserRule) error {
	if msgpolicy.RequiresAudience(m.ConvType, m.VisibilityScope) {
		rows := make([]po.MessageReadState, 0, len(rules))
		for _, rule := range rules {
			row := po.MessageReadState{ConvId: m.ConvId, Uid: rule.Uid,
				PreviewMsgSeq: m.MsgSeq, PreviewVisibleFromSeq: m.MsgSeq, PreviewSrvTs: m.SrvTs}
			if msgpolicy.CountsUnread(m.UnreadMode, m.SenderUid, rule.Uid, rule.IsUnreadTarget != 0) {
				row.MsgCount = -1
			}
			rows = append(rows, row)
		}
		if err := s.Reads.AppendPreviewsTx(ctx, tx, rows); err != nil {
			return err
		}
		head.MsgSeq = m.MsgSeq
		return nil
	}
	head.PreviewMsgSeq, head.PreviewVisibleFromSeq, head.PreviewSrvTs = m.MsgSeq, m.MsgSeq, m.SrvTs
	if m.UnreadMode == msgpolicy.UnreadAllVisible {
		if err := s.Reads.AdjustCountsTx(ctx, tx, m.ConvId, []uint64{m.SenderUid}, 1); err != nil {
			return err
		}
		head.TotalMsgCount++
	} else if m.UnreadMode != msgpolicy.UnreadNone {
		targets := make([]uint64, 0, len(rules))
		for _, rule := range rules {
			if msgpolicy.CountsUnread(m.UnreadMode, m.SenderUid, rule.Uid, rule.IsUnreadTarget != 0) {
				targets = append(targets, rule.Uid)
			}
		}
		if err := s.Reads.AdjustCountsTx(ctx, tx, m.ConvId, targets, -1); err != nil {
			return err
		}
	}
	head.MsgSeq = m.MsgSeq
	return nil
}

func (s *Store) advanceHead(ctx context.Context, tx *gorm.DB, head *po.MessageCommitHead, event uint64) error {
	if err := s.Heads.AdvanceTx(ctx, tx, head, event); err != nil {
		return err
	}
	head.EventSeq = event
	return nil
}
