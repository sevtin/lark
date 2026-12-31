package repo

import (
	"errors"
	"github.com/DATA-DOG/go-sqlmock"
	"gorm.io/driver/mysql"
	"gorm.io/gorm"
	"testing"
)

func TestIsMutualRequiresBothActiveDirections(t *testing.T) {
	raw, mock, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	defer raw.Close()
	db, err := gorm.Open(mysql.New(mysql.Config{Conn: raw, SkipInitializeWithVersion: true}), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	r := NewFriendRepository(db)
	for _, count := range []int64{0, 1, 2} {
		mock.ExpectQuery("SELECT count\\(\\*\\) FROM `friend` WHERE deleted_ts=0 AND \\(\\(uid=\\? AND friend_uid=\\?\\) OR \\(uid=\\? AND friend_uid=\\?\\)\\)").WithArgs(10, 20, 20, 10).WillReturnRows(sqlmock.NewRows([]string{"count"}).AddRow(count))
		mutual, err := r.IsMutual(t.Context(), 10, 20)
		if err != nil || mutual != (count == 2) {
			t.Fatalf("count=%d mutual=%v err=%v", count, mutual, err)
		}
	}
	failure := errors.New("database unavailable")
	mock.ExpectQuery("SELECT count").WillReturnError(failure)
	mutual, err := r.IsMutual(t.Context(), 10, 20)
	if mutual || !errors.Is(err, failure) {
		t.Fatalf("failure lost: %v %v", mutual, err)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}
