package service

import (
	"context"
	"testing"

	"github.com/DATA-DOG/go-sqlmock"
	"gorm.io/driver/mysql"
	"gorm.io/gorm"

	"lark/apps/history/testutil"
	"lark/domain/repo"
	pb "lark/pkg/proto/pb_conversation"
)

type clearHeads struct {
	repo.MessageCommitHeadRepository
}

func (clearHeads) CommittedSeq(context.Context, uint64) (uint64, error) { return 10, nil }

func TestClearCommitsBothPersonalWatermarks(t *testing.T) {
	raw, mock, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	defer raw.Close()
	db, err := gorm.Open(mysql.New(mysql.Config{Conn: raw, SkipInitializeWithVersion: true}), &gorm.Config{SkipDefaultTransaction: true})
	if err != nil {
		t.Fatal(err)
	}
	mock.ExpectBegin()
	mock.ExpectQuery("SELECT .* FROM .conversation. WHERE .* FOR UPDATE").
		WithArgs(9, 1).WillReturnRows(sqlmock.NewRows([]string{"conv_id", "conv_type", "conv_status"}).AddRow(9, 2, 0))
	mock.ExpectQuery("SELECT .* FROM .conversation_member. WHERE .* FOR UPDATE").
		WithArgs(9, 42, 1).WillReturnRows(sqlmock.NewRows([]string{"conv_id", "member_uid", "member_status", "clear_seq"}).AddRow(9, 42, 0, 12))
	mock.ExpectQuery("SELECT .* FROM .user_conversation. WHERE .* FOR UPDATE").
		WithArgs(42, 9, 1).WillReturnRows(sqlmock.NewRows([]string{"uid", "conv_id", "clear_seq", "state_ver"}).AddRow(42, 9, 11, 3))
	// Existing clear watermarks must never regress even when the observed message head is lower.
	mock.ExpectExec("UPDATE .conversation_member. SET .clear_seq.=. WHERE .*").WithArgs(12, 9, 42).WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectExec("UPDATE .user_conversation. SET .*").WithArgs(12, 0, 1234, 42, 9).WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectExec("INSERT INTO `conversation_sync_pending`").WithArgs(uint64(42), uint64(9)).WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectCommit()
	s := &conversationService{nowMillis: func() int64 { return 1234 }, conversations: repo.NewConversationRepository(db), members: repo.NewConversationMemberRepository(db), query: QueryDependencies{DB: db, Pending: repo.NewConversationSyncPendingRepository(db), Users: repo.NewUserConversationRepository(db), History: testutil.NewMessageQueryClient(t, testutil.MessageQueryDependencies{Heads: clearHeads{}})}}
	resp, err := s.Clear(t.Context(), &pb.ClearReq{Uid: 42, ConvId: 9, ConvType: 2})
	if err != nil || resp.Code != 0 || resp.Data.StateVer != 4 {
		t.Fatalf("clear: %v %v", resp, err)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}
