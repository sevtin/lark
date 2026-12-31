package repo

import (
	"errors"
	"testing"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/go-sql-driver/mysql"
	"lark/domain/po"
	"lark/pkg/common/xmysql"
)

func TestPersonalDeleteBusinessKeyConflict(t *testing.T) {
	db, mock := userRepositoryDB(t)
	r := NewMessageUserDeleteRepository(nil)
	row := &po.MessageUserDelete{ConvId: 1, Uid: 7, MsgSeq: 3, CreatedTs: 100}
	if _, err := r.CreateTx(t.Context(), nil, row); !errors.Is(err, xmysql.ErrNoTransaction) {
		t.Fatalf("nil transaction: %v", err)
	}
	mock.ExpectBegin()
	tx := db.Begin()
	duplicate := &mysql.MySQLError{Number: 1062, Message: "Duplicate entry '1-7-3' for key 'message_user_delete.PRIMARY'"}
	failed := &mysql.MySQLError{Number: 1205, Message: "Lock wait timeout exceeded"}
	for _, tc := range []struct {
		err      error
		inserted bool
		wantErr  bool
	}{
		{nil, true, false}, {duplicate, false, false}, {failed, false, true},
	} {
		q := mock.ExpectExec("INSERT INTO `message_user_delete`").WithArgs(1, 7, 3, 100)
		if tc.err == nil {
			q.WillReturnResult(sqlmock.NewResult(0, 1))
		} else {
			q.WillReturnError(tc.err)
		}
		inserted, err := r.CreateTx(t.Context(), tx, row)
		if inserted != tc.inserted || (err != nil) != tc.wantErr || tc.wantErr && !errors.Is(err, tc.err) {
			t.Fatalf("inserted=%t error=%v for %v", inserted, err, tc.err)
		}
	}
	mock.ExpectRollback()
	tx.Rollback()
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}
