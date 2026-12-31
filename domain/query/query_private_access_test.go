package query

import (
	"errors"
	"regexp"
	"testing"

	"github.com/DATA-DOG/go-sqlmock"
	"gorm.io/driver/mysql"
	"gorm.io/gorm"

	"lark/pkg/constant"
)

func TestPrivateAccessProjection(t *testing.T) {
	pool, mock, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	db, err := gorm.Open(mysql.New(mysql.Config{Conn: pool, SkipInitializeWithVersion: true}), &gorm.Config{DisableAutomaticPing: true})
	if err != nil {
		t.Fatal(err)
	}

	q := NewPrivateAccessQuery(db)
	join := regexp.QuoteMeta("LEFT JOIN conversation_member AS m ON m.conv_id=c.conv_id AND m.member_uid=? AND m.member_status=? WHERE c.conv_id=? AND c.deleted_ts=0")
	expect := func() *sqlmock.ExpectedQuery {
		return mock.ExpectQuery(join).WithArgs(10, constant.ConversationMemberActive, 9, 1)
	}
	columns := []string{"conv_id", "member_uid", "clear_seq", "member_clear_seq", "min_visible_seq", "join_ver", "alias"}
	expect().WillReturnRows(sqlmock.NewRows(columns).AddRow(9, 10, 3, 4, 5, 6, "member"))
	data, err := q.Get(t.Context(), 9, 10)
	if err != nil || data.ConvId != 9 || data.MemberUid != 10 || data.ClearSeq != 3 || data.MemberClearSeq != 4 || data.MinVisibleSeq != 5 || data.JoinVer != 6 || data.Alias != "member" {
		t.Fatalf("invalid projection: %v %v", data, err)
	}
	expect().WillReturnRows(sqlmock.NewRows(columns).AddRow(9, nil, 3, nil, nil, nil, nil))
	data, err = q.Get(t.Context(), 9, 10)
	if err != nil || data.ConvId != 9 || data.MemberUid != 0 || data.ClearSeq != 3 {
		t.Fatalf("missing member: %v %v", data, err)
	}
	expect().WillReturnRows(sqlmock.NewRows(columns))
	if _, err = q.Get(t.Context(), 9, 10); !errors.Is(err, gorm.ErrRecordNotFound) {
		t.Fatalf("missing conversation: %v", err)
	}
	fault := errors.New("unavailable")
	expect().WillReturnError(fault)
	if _, err = q.Get(t.Context(), 9, 10); !errors.Is(err, fault) {
		t.Fatalf("lost cause: %v", err)
	}
	if err = mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}
