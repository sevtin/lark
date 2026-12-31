package repo

import (
	"errors"
	"regexp"
	"testing"

	"github.com/DATA-DOG/go-sqlmock"

	"lark/pkg/common/xmysql"
)

func TestMessageAudienceReadUsesSuppliedTransaction(t *testing.T) {
	db, mock := userRepositoryDB(t)
	r := NewMessageUserRuleRepository(nil)
	if _, err := r.ListTx(t.Context(), nil, 42, 3); !errors.Is(err, xmysql.ErrNoTransaction) {
		t.Fatalf("nil transaction: %v", err)
	}
	pool, _ := db.DB()
	pool.SetMaxOpenConns(1)
	mock.ExpectBegin()
	tx := db.Begin()
	mock.ExpectQuery("SELECT conv_id,msg_seq,uid,is_unread_target FROM `message_user_rule` WHERE conv_id=\\? AND msg_seq=\\?").WithArgs(42, 3).WillReturnRows(sqlmock.NewRows([]string{"conv_id", "msg_seq", "uid", "is_unread_target"}).AddRow(42, 3, 10, 0))
	rows, err := r.ListTx(t.Context(), tx, 42, 3)
	if err != nil || len(rows) != 1 || rows[0].Uid != 10 {
		t.Fatalf("transaction audience: %v %v", rows, err)
	}
	mock.ExpectRollback()
	tx.Rollback()
}

func TestUnreadTargetTxUsesOnlyPersonalRule(t *testing.T) {
	db, mock := userRepositoryDB(t)
	r := NewMessageUserRuleRepository(nil)
	if _, _, err := r.UnreadTargetTx(t.Context(), nil, 42, 3, 10); !errors.Is(err, xmysql.ErrNoTransaction) {
		t.Fatalf("nil transaction: %v", err)
	}
	mock.ExpectBegin()
	tx := db.Begin()
	query := regexp.QuoteMeta("SELECT is_unread_target FROM `message_user_rule` WHERE conv_id=? AND msg_seq=? AND uid=?")
	for _, tc := range []struct {
		uid      uint64
		present  bool
		targeted bool
	}{
		{10, true, false},
		{11, true, true},
		{12, false, false},
	} {
		rows := sqlmock.NewRows([]string{"is_unread_target"})
		if tc.present {
			if tc.targeted {
				rows.AddRow(1)
			} else {
				rows.AddRow(0)
			}
		}
		mock.ExpectQuery(query).WithArgs(42, 3, tc.uid).WillReturnRows(rows)
		present, targeted, err := r.UnreadTargetTx(t.Context(), tx, 42, 3, tc.uid)
		if err != nil || present != tc.present || targeted != tc.targeted {
			t.Fatalf("uid=%d present=%v targeted=%v err=%v", tc.uid, present, targeted, err)
		}
	}
	failure := errors.New("personal rule unavailable")
	mock.ExpectQuery(query).WithArgs(42, 3, 13).WillReturnError(failure)
	if _, _, err := r.UnreadTargetTx(t.Context(), tx, 42, 3, 13); !errors.Is(err, failure) {
		t.Fatalf("lost query error: %v", err)
	}
	mock.ExpectRollback()
	tx.Rollback()
}
