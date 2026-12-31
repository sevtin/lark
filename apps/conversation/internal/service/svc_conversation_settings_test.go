package service

import (
	"errors"
	"testing"

	"github.com/DATA-DOG/go-sqlmock"
	"gorm.io/driver/mysql"
	"gorm.io/gorm"

	"lark/domain/repo"
	"lark/pkg/constant"
)

func TestSettingsReadVersionBeforeCommit(t *testing.T) {
	for _, tc := range []struct {
		name          string
		readFailure   bool
		commitFailure bool
	}{
		{name: "commit"},
		{name: "rollback on version read failure", readFailure: true},
		{name: "no version on commit failure", commitFailure: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			raw, mock, err := sqlmock.New()
			if err != nil {
				t.Fatal(err)
			}
			defer raw.Close()
			db, err := gorm.Open(mysql.New(mysql.Config{Conn: raw, SkipInitializeWithVersion: true}), &gorm.Config{SkipDefaultTransaction: true})
			if err != nil {
				t.Fatal(err)
			}
			s := &conversationService{
				nowMillis:     func() int64 { return 1234 },
				conversations: repo.NewConversationRepository(db),
				members:       repo.NewConversationMemberRepository(db),
				query: QueryDependencies{
					DB:      db,
					Pending: repo.NewConversationSyncPendingRepository(db),
					Users:   repo.NewUserConversationRepository(db),
				},
			}
			mock.ExpectQuery("FROM .conversation. WHERE").WithArgs(9, 1).
				WillReturnRows(sqlmock.NewRows([]string{"conv_id", "conv_type"}).AddRow(9, constant.ConversationTypeGroup))
			mock.ExpectQuery("FROM .conversation_member. WHERE").WithArgs(9, 42, 1).
				WillReturnRows(sqlmock.NewRows([]string{"member_uid"}).AddRow(42))
			mock.ExpectBegin()
			mock.ExpectExec("UPDATE .user_conversation. SET .state_ver.=state_ver\\+1,.*member_status=0 AND removed_ts=0").
				WithArgs(0, 1234, 42, 9).WillReturnResult(sqlmock.NewResult(0, 1))
			read := mock.ExpectQuery("SELECT .state_ver. FROM .user_conversation. WHERE uid=\\? AND conv_id=\\? LIMIT").WithArgs(42, 9, 1)
			if tc.readFailure {
				read.WillReturnError(errors.New("read failed"))
				mock.ExpectRollback()
			} else {
				read.WillReturnRows(sqlmock.NewRows([]string{"state_ver"}).AddRow(7))
				mock.ExpectExec("INSERT INTO .conversation_sync_pending.").WithArgs(42, 9).WillReturnResult(sqlmock.NewResult(0, 1))
				commit := mock.ExpectCommit()
				if tc.commitFailure {
					commit.WillReturnError(errors.New("commit failed"))
				}
			}
			data, code, _, err := s.updateSettings(t.Context(), 42, 9, constant.ConversationTypeGroup, map[string]any{"unread_mark": 0})
			if tc.readFailure || tc.commitFailure {
				if err == nil || data != nil {
					t.Fatalf("failed update returned %v, %v", data, err)
				}
			} else if err != nil || code != 0 || data.GetStateVer() != 7 {
				t.Fatalf("update returned %v, %d, %v", data, code, err)
			}
			if err := mock.ExpectationsWereMet(); err != nil {
				t.Fatal(err)
			}
		})
	}
}
