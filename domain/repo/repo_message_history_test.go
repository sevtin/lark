package repo

import (
	"github.com/DATA-DOG/go-sqlmock"
	"regexp"
	"testing"
)

func TestHistorySequenceQueryUsesExclusiveCursorAndProjection(t *testing.T) {
	for _, test := range []struct {
		forward   bool
		cursor    uint64
		predicate string
		order     string
	}{
		{false, 0, "", "DESC"}, {false, 10, " AND msg_seq<?", "DESC"}, {true, 10, " AND msg_seq>?", "ASC"},
	} {
		db, mock := userRepositoryDB(t)
		base := "conv_id=? AND deleted_ts=0"
		if test.predicate != "" {
			base = "(" + base + ")"
		}
		query := "SELECT `msg_seq` FROM `message` WHERE " + base + test.predicate + " ORDER BY msg_seq " + test.order + " LIMIT ?"
		if test.cursor == 0 && !test.forward {
			mock.ExpectQuery(regexp.QuoteMeta(query)).WithArgs(2, 21).WillReturnRows(sqlmock.NewRows([]string{"msg_seq"}).AddRow(9))
		} else {
			mock.ExpectQuery(regexp.QuoteMeta(query)).WithArgs(2, test.cursor, 21).WillReturnRows(sqlmock.NewRows([]string{"msg_seq"}).AddRow(9))
		}
		seqs, err := NewMessageRepository(db).Sequences(t.Context(), 2, test.cursor, test.forward, 21)
		if err != nil || len(seqs) != 1 || seqs[0] != 9 {
			t.Fatalf("history projection: %v %v", seqs, err)
		}
	}
}

func TestHistoryMetadataQueriesKeepStatusAndExclusiveOrder(t *testing.T) {
	for _, test := range []struct {
		cursor           uint64
		forward          bool
		predicate, order string
	}{
		{0, false, "conv_id=? AND deleted_ts=0", "DESC"},
		{10, false, "(conv_id=? AND deleted_ts=0) AND msg_seq<?", "DESC"},
		{10, true, "(conv_id=? AND deleted_ts=0) AND msg_seq>?", "ASC"},
	} {
		db, mock := userRepositoryDB(t)
		query := "SELECT conv_id,msg_seq,sender_uid,visibility_scope,unread_mode,status,srv_ts,msg_type,ref_seq,change_seq FROM `message` WHERE " + test.predicate + " ORDER BY msg_seq " + test.order + " LIMIT ?"
		expectation := mock.ExpectQuery(regexp.QuoteMeta(query))
		if test.cursor == 0 {
			expectation.WithArgs(2, 201)
		} else {
			expectation.WithArgs(2, test.cursor, 201)
		}
		expectation.WillReturnRows(sqlmock.NewRows([]string{"conv_id", "msg_seq", "status", "change_seq"}).AddRow(2, 9, 1, 42))
		rows, err := NewMessageRepository(db).HistoryMetadata(t.Context(), 2, test.cursor, 0, test.forward, 201)
		if err != nil || len(rows) != 1 || rows[0].Status != 1 || rows[0].ChangeSeq != 42 {
			t.Fatalf("metadata: %v %v", rows, err)
		}
		if err := mock.ExpectationsWereMet(); err != nil {
			t.Fatal(err)
		}
	}
}

func TestHistoryMetadataAppliesExclusiveLowerBound(t *testing.T) {
	db, mock := userRepositoryDB(t)
	columns := "conv_id,msg_seq,sender_uid,visibility_scope,unread_mode,status,srv_ts,msg_type,ref_seq,change_seq"
	query := "SELECT " + columns + " FROM `message` WHERE (conv_id=? AND deleted_ts=0) AND msg_seq>? AND msg_seq<? ORDER BY msg_seq DESC LIMIT ?"
	mock.ExpectQuery(regexp.QuoteMeta(query)).WithArgs(2, 7, 10, 21).
		WillReturnRows(sqlmock.NewRows([]string{"conv_id", "msg_seq"}).AddRow(2, 9))
	query = "SELECT " + columns + " FROM `message` WHERE (conv_id=? AND deleted_ts=0) AND msg_seq>? ORDER BY msg_seq ASC LIMIT ?"
	mock.ExpectQuery(regexp.QuoteMeta(query)).WithArgs(2, 7, 21).
		WillReturnRows(sqlmock.NewRows([]string{"conv_id", "msg_seq"}).AddRow(2, 8))
	repository := NewMessageRepository(db)
	if rows, err := repository.HistoryMetadata(t.Context(), 2, 10, 7, false, 21); err != nil || len(rows) != 1 || rows[0].MsgSeq != 9 {
		t.Fatalf("backward metadata: %v %v", rows, err)
	}
	if rows, err := repository.HistoryMetadata(t.Context(), 2, 5, 7, true, 21); err != nil || len(rows) != 1 || rows[0].MsgSeq != 8 {
		t.Fatalf("forward metadata: %v %v", rows, err)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

func TestHistoryBodiesAreOneScopedNormalMessageQuery(t *testing.T) {
	db, mock := userRepositoryDB(t)
	columns := "conv_id,conv_type,msg_seq,srv_msg_id,cli_msg_id,root_seq,reply_seq,forward_parent_id,sender_uid,receiver_uid,sender_platform,sender_name,sender_avatar,source,msg_type,body,visibility_scope,unread_mode,status,sent_ts,srv_ts,ref_seq,change_seq"
	query := "SELECT " + columns + " FROM `message` WHERE conv_id=? AND msg_seq IN (?,?) AND deleted_ts=0 AND status=0"
	mock.ExpectQuery(regexp.QuoteMeta(query)).WithArgs(2, 9, 8).WillReturnRows(sqlmock.NewRows([]string{"conv_id", "msg_seq", "body", "change_seq"}).AddRow(2, 9, "body", 42))
	repository := NewMessageRepository(db)
	rows, err := repository.HistoryMessages(t.Context(), 2, []uint64{9, 8})
	if err != nil || len(rows) != 1 || string(rows[0].Body) != "body" || rows[0].MsgSeq != 9 {
		t.Fatalf("bodies: %v %v", rows, err)
	}
	if rows, err = repository.HistoryMessages(t.Context(), 2, nil); err != nil || len(rows) != 0 {
		t.Fatalf("empty body query: %v %v", rows, err)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}
