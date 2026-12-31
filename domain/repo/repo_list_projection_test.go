package repo

import (
	"database/sql/driver"
	"math"
	"regexp"
	"strings"
	"testing"

	"github.com/DATA-DOG/go-sqlmock"
)

func TestListMetadataReadsAreOrdinaryAndKeepProjectionAndBounds(t *testing.T) {
	db, mock := userRepositoryDB(t)
	query := "SELECT conv_id,msg_seq,sender_uid,visibility_scope,unread_mode,status,srv_ts,msg_type,ref_seq,change_seq FROM `message` WHERE (conv_id=? AND msg_seq>? AND msg_seq<=? AND deleted_ts=0) AND msg_seq<? ORDER BY msg_seq DESC LIMIT ?"
	mock.ExpectQuery(regexp.QuoteMeta(query)).WithArgs(9, 70, 100, 80, 500).WillReturnRows(sqlmock.NewRows([]string{"conv_id", "msg_seq", "visibility_scope", "unread_mode", "ref_seq"}).AddRow(9, 79, 1, 2, 70))
	rows, err := NewMessageRepository(db).ListMetadata(t.Context(), 9, 80, 70, 100, 500)
	if err != nil || len(rows) != 1 || rows[0].MsgSeq != 79 || rows[0].RefSeq != 70 || rows[0].VisibilityScope != 1 || rows[0].UnreadMode != 2 {
		t.Fatalf("metadata projection: %v %v", rows, err)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

func TestPersonalDeletionLookupUsesExactDenseOrSparsePositions(t *testing.T) {
	for _, test := range []struct {
		name      string
		seqs      []uint64
		condition string
		args      []driver.Value
	}{
		{"dense", []uint64{12, 10, 11, 10}, "msg_seq BETWEEN ? AND ?", []driver.Value{uint64(10), uint64(12)}},
		{"sparse recall", []uint64{1000, 1}, "msg_seq IN (?,?)", []driver.Value{uint64(1000), uint64(1)}},
		{"duplicate with hole", []uint64{1, 1, 3}, "msg_seq IN (?,?,?)", []driver.Value{uint64(1), uint64(1), uint64(3)}},
		{"large positions", []uint64{math.MaxInt64, math.MaxInt64 - 1}, "msg_seq BETWEEN ? AND ?", []driver.Value{uint64(math.MaxInt64 - 1), uint64(math.MaxInt64)}},
	} {
		t.Run(test.name, func(t *testing.T) {
			db, mock := userRepositoryDB(t)
			condition := test.condition
			if strings.Contains(condition, "BETWEEN") {
				condition = "(" + condition + ")"
			}
			query := "SELECT `msg_seq` FROM `message_user_delete` WHERE (conv_id=? AND uid=?) AND " + condition
			args := append([]driver.Value{uint64(9), uint64(42)}, test.args...)
			mock.ExpectQuery(regexp.QuoteMeta(query)).WithArgs(args...).WillReturnRows(sqlmock.NewRows([]string{"msg_seq"}).AddRow(test.seqs[0]))
			rows, err := NewMessageUserDeleteRepository(db).FindDeleted(t.Context(), 9, 42, test.seqs)
			if err != nil || len(rows) != 1 || rows[0] != test.seqs[0] {
				t.Fatalf("positions: %v %v", rows, err)
			}
			if err := mock.ExpectationsWereMet(); err != nil {
				t.Fatal(err)
			}
		})
	}
}
