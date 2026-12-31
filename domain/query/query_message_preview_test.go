package query

import (
	"errors"
	"testing"

	"github.com/DATA-DOG/go-sqlmock"
	"gorm.io/driver/mysql"
	"gorm.io/gorm"

	dto "lark/pkg/proto/dto_msg"
)

func TestPreviewBatchQueriesKeepCompositePositionsAndIdentity(t *testing.T) {
	pool, mock, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	db, err := gorm.Open(mysql.New(mysql.Config{Conn: pool, SkipInitializeWithVersion: true}), &gorm.Config{DisableAutomaticPing: true})
	if err != nil {
		t.Fatal(err)
	}
	positions := []*dto.MessagePosition{{ConvId: 9, MsgSeq: 6}, {ConvId: 10, MsgSeq: 6}}
	previews := NewMessagePreviewQuery(db)
	const statement = "LEFT JOIN message_user_delete d .* LEFT JOIN message_user_delete ref .* LEFT JOIN message_user_rule a .* WHERE .*m.conv_id,m.msg_seq"
	mock.ExpectQuery(statement).WithArgs(42, 42, 42, 9, 6, 10, 6).WillReturnRows(sqlmock.NewRows([]string{"conv_id", "msg_seq", "ref_deleted", "unread_target"}).AddRow(9, 6, true, nil).AddRow(10, 6, false, 0))
	rows, err := previews.Candidates(t.Context(), 42, positions)
	if err != nil || len(rows) != 2 || rows[0].Message.ConvId != 9 || !rows[0].RefDeleted || rows[0].UnreadTarget != nil || rows[1].UnreadTarget == nil || *rows[1].UnreadTarget != 0 {
		t.Fatalf("invalid candidates: %v %v", rows, err)
	}
	fault := errors.New("failed")
	mock.ExpectQuery(statement).WillReturnError(fault)
	if _, err := previews.Candidates(t.Context(), 42, positions); !errors.Is(err, fault) {
		t.Fatal(err)
	}
	if _, err := previews.Candidates(t.Context(), 42, nil); err != nil {
		t.Fatal(err)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}
