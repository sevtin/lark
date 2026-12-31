package query

import (
	"errors"
	"regexp"
	"testing"

	"github.com/DATA-DOG/go-sqlmock"
	"gorm.io/driver/mysql"
	"gorm.io/gorm"
)

func TestMessagePositionsErrorAndEmptyInput(t *testing.T) {
	pool, mock, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	db, err := gorm.Open(mysql.New(mysql.Config{Conn: pool, SkipInitializeWithVersion: true}), &gorm.Config{DisableAutomaticPing: true})
	if err != nil {
		t.Fatal(err)
	}
	counts := NewMessageCountQuery(db)
	if data, err := counts.Positions(t.Context(), 42, nil, false); err != nil || len(data.Heads)+len(data.Reads) != 0 {
		t.Fatalf("empty: %v", err)
	}
	fault := errors.New("database unavailable")
	statement := regexp.QuoteMeta("SELECT s.epoch,h.conv_id,h.msg_seq,h.event_seq,h.total_msg_count, r.uid,r.read_seq,r.state_ver,r.has_deletes,r.msg_count FROM service_state s LEFT JOIN message_commit_head h")
	mock.ExpectQuery(statement).WithArgs(9, 42).WillReturnRows(sqlmock.NewRows([]string{"epoch", "conv_id"}).AddRow("current", nil))
	data, err := counts.Positions(t.Context(), 42, []uint64{9}, true)
	if err != nil || data.Epoch != "current" || len(data.Heads)+len(data.Reads) != 0 {
		t.Fatalf("missing head: %q %v %v %v", data.GetEpoch(), data.GetHeads(), data.GetReads(), err)
	}
	mock.ExpectQuery(statement).WithArgs(9, 42).WillReturnRows(sqlmock.NewRows([]string{
		"epoch", "conv_id", "msg_seq", "event_seq", "total_msg_count", "uid", "read_seq", "state_ver", "has_deletes", "msg_count",
	}).AddRow("current", 9, 7, 8, 4, 42, 3, 2, true, 1))
	data, err = counts.Positions(t.Context(), 42, []uint64{9}, true)
	if err != nil || len(data.Heads) != 1 || len(data.Reads) != 1 ||
		data.Heads[0].EventSeq != 8 || data.Reads[0].StateVer != 2 ||
		data.Heads[0].TotalMsgCount != 4 || data.Reads[0].MsgCount != 1 {
		t.Fatalf("version source lost stored counts: %v %v", data, err)
	}
	mock.ExpectQuery(statement).WithArgs(9, 42).WillReturnError(fault)
	if _, err := counts.Positions(t.Context(), 42, []uint64{9}, true); !errors.Is(err, fault) {
		t.Fatalf("lost query cause: %v", err)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

func TestMessagePositionsFullReadUsesStoredCounts(t *testing.T) {
	pool, mock, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	db, err := gorm.Open(mysql.New(mysql.Config{Conn: pool, SkipInitializeWithVersion: true}), &gorm.Config{DisableAutomaticPing: true})
	if err != nil {
		t.Fatal(err)
	}
	mock.ExpectQuery("SELECT s\\.epoch,h\\.conv_id,h\\.msg_seq,h\\.event_seq,h\\.total_msg_count, r\\.uid,r\\.read_seq,r\\.state_ver,r\\.has_deletes,r\\.msg_count").
		WithArgs(uint64(9), uint64(42)).
		WillReturnRows(sqlmock.NewRows([]string{"epoch", "conv_id", "msg_seq", "event_seq", "total_msg_count", "uid", "read_seq", "state_ver", "msg_count"}).
			AddRow("current", 9, 7, 8, 4, 42, 3, 2, 1))
	data, err := NewMessageCountQuery(db).Positions(t.Context(), 42, []uint64{9}, false)
	if err != nil || len(data.Heads) != 1 || len(data.Reads) != 1 || data.Heads[0].TotalMsgCount != 4 || data.Reads[0].MsgCount != 1 {
		t.Fatalf("full source counts: %v %v", data, err)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}
