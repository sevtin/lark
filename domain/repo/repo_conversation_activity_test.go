package repo

import (
	"errors"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"

	"lark/domain/po"
)

func TestConversationActivityUpsertUsesControlledTimestamp(t *testing.T) {
	const refreshedMillis = uint64(1735000000123)
	now := func() time.Time { return time.UnixMilli(int64(refreshedMillis)) }

	t.Run("public", func(t *testing.T) {
		db, mock := userRepositoryDB(t)
		repository := NewConversationPublicActivityRepository(db).(*conversationPublicActivityRepository)
		repository.now = now
		mock.ExpectExec("INSERT INTO conversation_public_activity").
			WithArgs(uint64(7), "epoch", uint64(9), uint64(10), uint64(9), uint64(0), uint64(12), refreshedMillis).
			WillReturnResult(sqlmock.NewResult(0, 1))
		if err := repository.UpsertBatch(t.Context(), []po.ConversationPublicActivity{{
			ConvId: 7, SourceEpoch: "epoch", MsgSeq: 9, EventSeq: 10, PreviewMsgSeq: 9, PreviewSrvTs: 12,
		}}); err != nil {
			t.Fatal(err)
		}
	})

	t.Run("personal write failure", func(t *testing.T) {
		db, mock := userRepositoryDB(t)
		repository := NewConversationPersonalActivityRepository(db).(*conversationPersonalActivityRepository)
		repository.now = now
		failure := errors.New("database unavailable")
		mock.ExpectExec("INSERT INTO conversation_personal_activity").
			WithArgs(uint64(2), uint64(7), "epoch", uint64(10), uint64(3), false, uint64(9), uint64(0), uint64(12), refreshedMillis).
			WillReturnError(failure)
		err := repository.UpsertBatch(t.Context(), []po.ConversationPersonalActivity{{
			Uid: 2, ConvId: 7, SourceEpoch: "epoch", SourceEventSeq: 10, SourceStateVer: 3, PreviewMsgSeq: 9, PreviewSrvTs: 12,
		}})
		if !errors.Is(err, failure) {
			t.Fatalf("write error = %v, want wrapped database error", err)
		}
	})
}
