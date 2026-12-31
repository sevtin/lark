package repo

import (
	"regexp"
	"testing"

	"github.com/DATA-DOG/go-sqlmock"
)

func TestFindListMessagesProjectsOnlyVisiblePreviewFields(t *testing.T) {
	db, mock := userRepositoryDB(t)
	repository := NewMessageRepository(db)
	query := "SELECT conv_id,msg_seq,msg_type,CASE WHEN msg_type=? THEN NULL ELSE body END AS body,status,srv_ts,source,sender_uid,CASE WHEN conv_type=? AND receiver_uid<>? THEN '' ELSE sender_name END AS sender_name,sender_avatar,change_seq FROM `message` WHERE (conv_id,msg_seq) IN ((?,?)) AND deleted_ts=0 AND status=0"
	mock.ExpectQuery(regexp.QuoteMeta(query)).WithArgs(7, 1, 55, 9, 6).
		WillReturnRows(sqlmock.NewRows([]string{
			"conv_id", "msg_seq", "msg_type", "body", "status", "srv_ts",
			"source", "sender_uid", "sender_name", "sender_avatar", "change_seq",
		}).AddRow(9, 6, 1, "preview", 0, 1234, 1, 42, "发送者", "avatar.png", 8))
	rows, err := repository.FindListMessages(t.Context(), 55, map[uint64]uint64{9: 6})
	if err != nil || len(rows) != 1 {
		t.Fatalf("preview rows: %v %v", rows, err)
	}
	row := rows[0]
	if row.ConvId != 9 || row.MsgSeq != 6 || row.MsgType != 1 || string(row.Body) != "preview" || row.Status != 0 || row.SrvTs != 1234 ||
		row.Source != 1 || row.SenderUid != 42 || row.SenderName != "发送者" ||
		row.SenderAvatar != "avatar.png" || row.ChangeSeq != 8 {
		t.Fatalf("unexpected preview: %v", row)
	}
	if rows, err := repository.FindListMessages(t.Context(), 55, nil); err != nil || len(rows) != 0 {
		t.Fatalf("empty positions: %v %v", rows, err)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

func TestForwardPositionUsesBothConversationAndServerMessageID(t *testing.T) {
	db, mock := userRepositoryDB(t)
	query := "SELECT `conv_id`,`conv_type`,`msg_seq`,`srv_msg_id` FROM `message` WHERE conv_id=? AND srv_msg_id=? AND deleted_ts=0 LIMIT ?"
	mock.ExpectQuery(regexp.QuoteMeta(query)).WithArgs(uint64(9), uint64(100), 1).
		WillReturnRows(sqlmock.NewRows([]string{"conv_id", "conv_type", "msg_seq", "srv_msg_id"}).AddRow(9, 2, 3, 100))
	position, err := NewMessageRepository(db).ForwardPosition(t.Context(), 9, 100)
	if err != nil || position.ConvId != 9 || position.ConvType != 2 || position.MsgSeq != 3 || position.SrvMsgId != 100 {
		t.Fatalf("forward position: %v %v", position, err)
	}
}

func TestMergedPreviewOmitsTheFullSnapshot(t *testing.T) {
	db, mock := userRepositoryDB(t)
	query := "SELECT conv_id,msg_seq,msg_type,CASE WHEN msg_type=? THEN NULL ELSE body END AS body,status,srv_ts,source,sender_uid,CASE WHEN conv_type=? AND receiver_uid<>? THEN '' ELSE sender_name END AS sender_name,sender_avatar,change_seq FROM `message` WHERE (conv_id,msg_seq) IN ((?,?)) AND deleted_ts=0 AND status=0"
	mock.ExpectQuery(regexp.QuoteMeta(query)).WithArgs(7, 1, 55, 9, 6).WillReturnRows(sqlmock.NewRows([]string{"conv_id", "msg_seq", "msg_type", "body", "status", "srv_ts", "source", "sender_uid", "sender_name", "sender_avatar", "change_seq"}).AddRow(9, 6, 7, nil, 0, 1234, 1, 42, "sender", "avatar", 8))
	rows, err := NewMessageRepository(db).FindListMessages(t.Context(), 55, map[uint64]uint64{9: 6})
	if err != nil || len(rows) != 1 || rows[0].MsgType != 7 || len(rows[0].Body) != 0 {
		t.Fatalf("merged preview: %v %v", rows, err)
	}
}
