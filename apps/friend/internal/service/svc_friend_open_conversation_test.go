package service

import (
	"fmt"
	"github.com/DATA-DOG/go-sqlmock"
	"gorm.io/driver/mysql"
	"gorm.io/gorm"
	"lark/domain/repo"
	pb "lark/pkg/proto/pb_friend"
	"testing"
)

func TestOpenConversationUsesOnlyCallerFriendship(t *testing.T) {
	for _, uid := range []uint64{42, 99} {
		t.Run(fmt.Sprint(uid), func(t *testing.T) {
			target := uint64(141) - uid
			raw, mock, err := sqlmock.New()
			if err != nil {
				t.Fatal(err)
			}
			defer raw.Close()
			db, err := gorm.Open(mysql.New(mysql.Config{Conn: raw, SkipInitializeWithVersion: true}), &gorm.Config{SkipDefaultTransaction: true})
			if err != nil {
				t.Fatal(err)
			}
			private := func() {
				mock.ExpectQuery("SELECT .* FROM .conversation. WHERE .* FOR UPDATE").WithArgs(42, 99, 1).WillReturnRows(sqlmock.NewRows([]string{"conv_id", "conv_type", "member_ver"}).AddRow(9, 1, 1))
			}
			mock.ExpectBegin()
			private()
			// No reverse friendship or personal row may be read or updated: it can be deleted.
			mock.ExpectQuery("SELECT .* FROM .friend. WHERE .* FOR UPDATE").WithArgs(uid, target, 1).WillReturnRows(sqlmock.NewRows([]string{"conv_id", "deleted_ts"}).AddRow(9, 0))
			private()
			mock.ExpectQuery("SELECT .* FROM .conversation_member. WHERE .* FOR UPDATE").WithArgs(9, uid, 1).
				WillReturnRows(sqlmock.NewRows([]string{"conv_id", "member_uid", "member_status", "clear_seq", "min_visible_seq"}).AddRow(9, uid, 0, 7, 12))
			mock.ExpectQuery("SELECT .* FROM .user_conversation. WHERE .* FOR UPDATE").WithArgs(uid, 9, 1).WillReturnRows(sqlmock.NewRows([]string{"conv_id", "removed_ts", "deleted_ts"}).AddRow(9, 100, 0))
			mock.ExpectExec("UPDATE .user_conversation. SET .clear_seq.=.,.deleted_ts.=.,.min_visible_seq.=.,.removed_ts.=.,.role.=.,.state_ver.=state_ver\\+1,.updated_ts.=. WHERE uid=\\? AND conv_id=\\?").WithArgs(7, 0, 12, 0, 0, 1234, uid, 9).WillReturnResult(sqlmock.NewResult(0, 1))
			mock.ExpectExec("INSERT INTO `conversation_sync_pending`").WithArgs(uid, uint64(9)).WillReturnResult(sqlmock.NewResult(0, 1))
			mock.ExpectCommit()
			s := &friendService{db: db, nowMillis: func() int64 { return 1234 }, states: deleteStates{}, blocks: accessBlocks{}, conversations: repo.NewConversationRepository(db), friends: repo.NewFriendRepository(db), members: repo.NewConversationMemberRepository(db), personal: repo.NewUserConversationRepository(db), syncPending: repo.NewConversationSyncPendingRepository(db)}
			resp, err := s.openPrivateConversation(t.Context(), &pb.OpenConversationReq{Uid: int64(uid), TargetUid: target})
			if err != nil || resp.Code != 0 || resp.GetData().GetConvId() != 9 {
				t.Fatalf("open: %v %v", resp, err)
			}
			if err := mock.ExpectationsWereMet(); err != nil {
				t.Fatal(err)
			}
		})
	}
}
