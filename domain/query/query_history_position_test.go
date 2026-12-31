package query

import (
	"errors"
	"testing"

	"github.com/DATA-DOG/go-sqlmock"
	"gorm.io/driver/mysql"
	"gorm.io/gorm"
)

func TestHistoryPositionCurrent(t *testing.T) {
	pool, mock, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	db, err := gorm.Open(mysql.New(mysql.Config{Conn: pool, SkipInitializeWithVersion: true}), &gorm.Config{DisableAutomaticPing: true})
	if err != nil {
		t.Fatal(err)
	}
	positions := NewHistoryPositionQuery(db)
	const statement = "FROM service_state s LEFT JOIN message_commit_head h ON h.conv_id=.*WHERE s.id=1"
	columns := []string{"epoch", "msg_seq", "event_seq"}
	for _, want := range []HistoryPosition{{ConvID: 9, Epoch: "current"}, {ConvID: 9, Epoch: "current", MsgSeq: 17, EventSeq: 21}} {
		mock.ExpectQuery(statement).WithArgs(want.ConvID).WillReturnRows(sqlmock.NewRows(columns).AddRow(want.Epoch, want.MsgSeq, want.EventSeq))
		if got, err := positions.Current(t.Context(), want.ConvID); err != nil || got != want {
			t.Fatalf("got %+v want %+v err=%v", got, want, err)
		}
	}
	mock.ExpectQuery(statement).WithArgs(9).WillReturnRows(sqlmock.NewRows(columns))
	if _, err := positions.Current(t.Context(), 9); err == nil {
		t.Fatal("missing epoch accepted")
	}
	fault := errors.New("unavailable")
	mock.ExpectQuery(statement).WithArgs(9).WillReturnError(fault)
	if _, err := positions.Current(t.Context(), 9); !errors.Is(err, fault) {
		t.Fatalf("lost cause %v", err)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}
