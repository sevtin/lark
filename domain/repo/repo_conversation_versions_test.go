package repo

import (
	"errors"
	"github.com/DATA-DOG/go-sqlmock"
	"lark/pkg/common/xmysql"
	"regexp"
	"testing"
)

func TestCompactVersionsOnlyReadOwnedActiveRows(t *testing.T) {
	db, mock := userRepositoryDB(t)
	mock.ExpectQuery(regexp.QuoteMeta("SELECT conv_id,state_ver,min_visible_seq,clear_seq,created_ts FROM `user_conversation` WHERE uid=? AND conv_id IN (?,?) AND member_status=0 AND removed_ts=0")).WithArgs(uint64(42), uint64(9), uint64(10)).WillReturnRows(sqlmock.NewRows([]string{"conv_id", "state_ver", "min_visible_seq", "clear_seq", "created_ts"}).AddRow(9, 7, 8, 5, 1234))
	personal, err := NewUserConversationRepository(db).FindVersions(t.Context(), 42, []uint64{9, 10})
	if err != nil || len(personal) != 1 || personal[0].StateVer != 7 || personal[0].MinVisibleSeq != 8 || personal[0].ClearSeq != 5 || personal[0].CreatedTs != 1234 {
		t.Fatalf("personal versions: %v %v", personal, err)
	}
	shared := NewConversationRepository(db)
	if rows, err := shared.FindVersions(t.Context(), nil); err != nil || len(rows) != 0 {
		t.Fatalf("empty: %v %v", rows, err)
	}
	mock.ExpectQuery(regexp.QuoteMeta("SELECT conv_id,sync_ver FROM `conversation` WHERE conv_id IN (?,?) AND deleted_ts=0")).WithArgs(uint64(9), uint64(10)).WillReturnRows(sqlmock.NewRows([]string{"conv_id", "sync_ver"}).AddRow(9, 3))
	rows, err := shared.FindVersions(t.Context(), []uint64{9, 10})
	if err != nil || len(rows) != 1 || rows[0].SyncVer != 3 {
		t.Fatalf("shared: %v %v", rows, err)
	}
	mock.ExpectQuery(regexp.QuoteMeta("SELECT conv_id,state_ver FROM `message_read_state` WHERE uid=?")).WithArgs(uint64(42)).WillReturnRows(sqlmock.NewRows([]string{"conv_id", "state_ver"}).AddRow(9, 11))
	messages, err := NewMessageReadStateRepository(db).ListVersions(t.Context(), 42)
	if err != nil || len(messages) != 1 || messages[0].StateVer != 11 {
		t.Fatalf("messages: %v %v", messages, err)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

func TestVersionUpdatesAreAtomicWithTheirOwnRow(t *testing.T) {
	db, mock := userRepositoryDB(t)
	tx := repositoryTransaction(t, db, mock)
	mock.ExpectExec(regexp.QuoteMeta("UPDATE `conversation` SET `conv_name`=?,`sync_ver`=sync_ver+1 WHERE conv_id=? AND deleted_ts=0")).WithArgs("", uint64(9)).WillReturnResult(sqlmock.NewResult(0, 1))
	if err := NewConversationRepository(db).UpdateTx(t.Context(), tx, 9, map[string]any{"conv_name": ""}); err != nil {
		t.Fatal(err)
	}
	mock.ExpectExec(regexp.QuoteMeta("UPDATE `user_conversation` SET `state_ver`=state_ver+1,`unread_mark`=? WHERE uid=? AND conv_id=?")).WithArgs(0, uint64(42), uint64(9)).WillReturnResult(sqlmock.NewResult(0, 1))
	if err := NewUserConversationRepository(db).UpdateTx(t.Context(), tx, 42, 9, map[string]any{"unread_mark": 0}); err != nil {
		t.Fatal(err)
	}
	reads := NewMessageReadStateRepository(db)
	if err := reads.RecordDeleteTx(t.Context(), nil, 9, 42, 1, false); !errors.Is(err, xmysql.ErrNoTransaction) {
		t.Fatalf("nil tx: %v", err)
	}
	if err := reads.AppendPreviewsTx(t.Context(), nil, nil); !errors.Is(err, xmysql.ErrNoTransaction) {
		t.Fatalf("nil append tx: %v", err)
	}
	if err := reads.ReplaceRecalledPreviewTx(t.Context(), nil, 9, nil, 1, 2, 3); !errors.Is(err, xmysql.ErrNoTransaction) {
		t.Fatalf("nil recall tx: %v", err)
	}
	mock.ExpectExec("INSERT INTO `message_read_state` .*ON DUPLICATE KEY UPDATE `has_deletes`=.*,`state_ver`=state_ver\\+1").WithArgs(uint64(9), uint64(42), uint64(1), true, int64(0), true).WillReturnResult(sqlmock.NewResult(0, 1))
	if err := reads.RecordDeleteTx(t.Context(), tx, 9, 42, 1, false); err != nil {
		t.Fatal(err)
	}
}
