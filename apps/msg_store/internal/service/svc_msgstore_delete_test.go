package service

import (
	"context"
	"errors"
	"gorm.io/gorm"
	"lark/domain/po"
	"lark/domain/repo"
	"lark/pkg/common/xsnowflake"
	pb "lark/pkg/proto/pb_msg"
	"testing"
)

type deleteTestMessages struct{ repo.MessageRepository }

func (deleteTestMessages) GetTx(context.Context, *gorm.DB, uint64, uint64) (*pb.Message, error) {
	return &pb.Message{SrvMsgId: 99}, nil
}

type deleteTestRows struct {
	repo.MessageUserDeleteRepository
	tx  *gorm.DB
	row *po.MessageUserDelete
}

func (r *deleteTestRows) CreateTx(_ context.Context, tx *gorm.DB, row *po.MessageUserDelete) (bool, error) {
	r.tx = tx
	r.row = row
	return true, nil
}

type deleteTestReads struct {
	repo.MessageReadStateRepository
	tx     *gorm.DB
	uid    uint64
	convID uint64
	err    error
}

func (r *deleteTestReads) RecordDeleteTx(_ context.Context, tx *gorm.DB, convID uint64, uid uint64, _ uint64, _ bool) error {
	r.tx = tx
	r.uid = uid
	r.convID = convID
	return r.err
}
func TestPersonalDeleteAdvancesOnlyActorsVersionInSameTransaction(t *testing.T) {
	// Snowflake initialization is shared by the message-store package's other tests.
	if err := xsnowflake.NewSnowflake(777); err != nil {
		t.Fatal(err)
	}
	tx := new(gorm.DB)
	rows, reads := new(deleteTestRows), new(deleteTestReads)
	s := &Store{nowMillis: func() int64 { return 1234 }, Messages: deleteTestMessages{}, Deletes: rows, Reads: reads}
	req := &pb.DeleteReq{Uid: 42, ConvId: 9, MsgSeq: 7}
	notice, err := s.deleteMessage(t.Context(), tx, &po.MessageCommitHead{ConvId: 9}, req)
	if err != nil || notice.Uid != 42 || rows.tx != tx || reads.tx != tx || reads.uid != 42 || reads.convID != 9 || rows.row.MsgSeq != 7 || rows.row.CreatedTs != 1234 {
		t.Fatalf("personal version transaction: notice=%v reads=%+v error=%v", notice, reads, err)
	}
	reads.err = errors.New("version write failed")
	if _, err := s.deleteMessage(t.Context(), tx, &po.MessageCommitHead{ConvId: 9}, req); !errors.Is(err, reads.err) {
		t.Fatalf("version failure lost: %v", err)
	}
}
