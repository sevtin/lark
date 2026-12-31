package repo

import (
	"errors"
	"testing"

	"github.com/DATA-DOG/go-sqlmock"

	"lark/domain/po"
	"lark/pkg/common/xmysql"
)

func TestPendingDeleteRequiresEveryClaimedKey(t *testing.T) {
	db, mock := userRepositoryDB(t)
	pending := NewConversationSyncPendingRepository(db)
	rows := []*po.ConversationSyncPending{{Uid: 0, ConvId: 1}, {Uid: 42, ConvId: 9}}
	if err := pending.DeleteTx(t.Context(), nil, rows); !errors.Is(err, xmysql.ErrNoTransaction) {
		t.Fatalf("missing transaction: %v", err)
	}
	tx := repositoryTransaction(t, db, mock)
	mock.ExpectExec("DELETE p FROM JSON_TABLE").WithArgs("[[0,1],[42,9]]").
		WillReturnResult(sqlmock.NewResult(0, 1))
	if err := pending.DeleteTx(t.Context(), tx, rows); err == nil {
		t.Fatal("incomplete acknowledgment accepted")
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}
