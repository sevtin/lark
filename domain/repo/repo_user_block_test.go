package repo

import (
	"errors"
	"regexp"
	"testing"

	"github.com/DATA-DOG/go-sqlmock"
	"gorm.io/driver/mysql"
	"gorm.io/gorm"
)

func TestFindSendingBlocksReadsOnlyActivePairDirections(t *testing.T) {
	raw, mock, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	defer raw.Close()
	db, err := gorm.Open(mysql.New(mysql.Config{Conn: raw, SkipInitializeWithVersion: true}), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	r := NewUserBlockRepository(db)
	if rows, err := r.FindSendingBlocks(t.Context(), 10, nil); err != nil || len(rows) != 0 {
		t.Fatalf("empty candidates: %v %v", rows, err)
	}
	query := "SELECT uid,blocked_uid FROM `user_block` WHERE deleted_ts=0 AND ((uid=? AND blocked_uid IN (?,?)) OR (blocked_uid=? AND uid IN (?,?)))"
	mock.ExpectQuery(regexp.QuoteMeta(query)).WithArgs(10, 20, 30, 10, 20, 30).
		WillReturnRows(sqlmock.NewRows([]string{"uid", "blocked_uid"}).AddRow(10, 20).AddRow(30, 10))
	rows, err := r.FindSendingBlocks(t.Context(), 10, []uint64{20, 30})
	if err != nil || len(rows) != 2 || rows[0].Uid != 10 || rows[0].BlockedUid != 20 || rows[1].Uid != 30 || rows[1].BlockedUid != 10 {
		t.Fatalf("blacklist query: %v %v", rows, err)
	}
	failure := errors.New("blacklist database unavailable")
	mock.ExpectQuery("SELECT uid,blocked_uid").WillReturnError(failure)
	if _, err := r.FindSendingBlocks(t.Context(), 10, []uint64{20}); !errors.Is(err, failure) {
		t.Fatalf("lost underlying error: %v", err)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}
