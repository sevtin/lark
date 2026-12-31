package service

import (
	"context"
	"errors"
	"testing"

	"gorm.io/gorm"

	"lark/domain/po"
	"lark/domain/repo"
	"lark/pkg/msgpolicy"
)

type sentCounts struct {
	repo.MessageReadStateRepository
	tx    *gorm.DB
	calls int
	err   error
}

func (r *sentCounts) AdjustCountsTx(_ context.Context, tx *gorm.DB, convID uint64, uids []uint64, count int64) error {
	if tx != r.tx || convID != 42 || len(uids) != 1 || (count == 1 && uids[0] != 7) || (count == -1 && uids[0] != 8) {
		return errors.New("incorrect sender or transaction")
	}
	r.calls++
	return r.err
}

func (r *sentCounts) AppendPreviewsTx(_ context.Context, tx *gorm.DB, rows []po.MessageReadState) error {
	if tx != r.tx || len(rows) != 2 || rows[0].Uid != 7 || rows[0].MsgCount != 0 || rows[1].Uid != 8 || rows[1].MsgCount != -1 || rows[0].PreviewMsgSeq != 12 || rows[1].PreviewVisibleFromSeq != 12 {
		return errors.New("invalid personal preview or count")
	}
	r.calls++
	return r.err
}

func TestAppendMessageState(t *testing.T) {
	reads := &sentCounts{tx: new(gorm.DB)}
	s := &Store{Reads: reads}
	head := &po.MessageCommitHead{ConvId: 42}
	rules := []po.MessageUserRule{{Uid: 7}, {Uid: 8, IsUnreadTarget: 1}}
	m := &po.Message{ConvId: 42, ConvType: 2, SenderUid: 7, MsgSeq: 10, UnreadMode: msgpolicy.UnreadAllVisible}
	if err := s.appendMessageState(t.Context(), reads.tx, head, m, rules); err != nil {
		t.Fatal(err)
	}
	m.MsgSeq = 12
	m.VisibilityScope = msgpolicy.VisibilitySelectedMembers
	if err := s.appendMessageState(t.Context(), reads.tx, head, m, rules); err != nil {
		t.Fatal(err)
	}
	if head.TotalMsgCount != 1 || head.MsgSeq != 12 || head.PreviewMsgSeq != 10 || reads.calls != 2 {
		t.Fatalf("head=%+v sender writes=%d", head, reads.calls)
	}
	m.UnreadMode = msgpolicy.UnreadSelectedVisible
	m.VisibilityScope = msgpolicy.VisibilityAllMembers
	rules = append(rules, po.MessageUserRule{Uid: 9})
	if err := s.appendMessageState(t.Context(), reads.tx, head, m, rules); err != nil || reads.calls != 3 || head.TotalMsgCount != 1 {
		t.Fatalf("selected targets: head=%+v err=%v", head, err)
	}
	m.UnreadMode = msgpolicy.UnreadAllVisible
	reads.err = errors.New("sender write failed")
	m.MsgSeq = 15
	m.VisibilityScope = msgpolicy.VisibilityAllMembers
	if err := s.appendMessageState(t.Context(), reads.tx, head, m, rules); !errors.Is(err, reads.err) || head.TotalMsgCount != 1 {
		t.Fatalf("head=%+v err=%v", head, err)
	}
}
