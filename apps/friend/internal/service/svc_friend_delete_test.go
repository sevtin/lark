package service

import (
	"context"
	"errors"
	"testing"

	"github.com/DATA-DOG/go-sqlmock"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"gorm.io/driver/mysql"
	"gorm.io/gorm"

	"lark/domain/repo"
	dto "lark/pkg/proto/dto_friend"
	pb "lark/pkg/proto/pb_friend"
)

type deleteStates struct{ repo.UserListStateRepository }

func (deleteStates) LockTx(context.Context, *gorm.DB, uint64, uint32, uint64) (*dto.UserListState, error) {
	return &dto.UserListState{}, nil
}
func (deleteStates) AdvanceTx(context.Context, *gorm.DB, uint64, uint32, uint64) (uint64, error) {
	return 7, nil
}

func TestDeleteRemovesOnlyCallerConversationAtomically(t *testing.T) {
	for _, scenario := range []string{"active", "already deleted friendship", "already removed conversation", "no conversation", "enqueue failure"} {
		t.Run(scenario, func(t *testing.T) {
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
				rows := sqlmock.NewRows([]string{"conv_id", "conv_type", "member_ver"})
				if scenario != "no conversation" {
					rows.AddRow(9, 1, 1)
				}
				mock.ExpectQuery("SELECT .* FROM .conversation. WHERE .* FOR UPDATE").WithArgs(42, 99, 1).WillReturnRows(rows)
			}
			mock.ExpectBegin()
			private()
			deleted := uint64(0)
			if scenario == "already deleted friendship" {
				deleted = 100
			}
			mock.ExpectQuery("SELECT .* FROM .friend. WHERE .* FOR UPDATE").WithArgs(42, 99, 1).
				WillReturnRows(sqlmock.NewRows([]string{"conv_id", "deleted_ts"}).AddRow(9, deleted))
			if deleted == 0 {
				mock.ExpectExec("UPDATE .friend. SET .*").WithArgs(1234, 1234, 7, 42, 99).WillReturnResult(sqlmock.NewResult(0, 1))
			}
			private()
			if scenario != "no conversation" {
				removed := uint64(0)
				if scenario == "already removed conversation" {
					removed = 100
				}
				mock.ExpectQuery("SELECT .* FROM .user_conversation. WHERE .* FOR UPDATE").WithArgs(42, 9, 1).
					WillReturnRows(sqlmock.NewRows([]string{"uid", "conv_id", "removed_ts", "state_ver"}).AddRow(42, 9, removed, 3))
				if removed == 0 {
					mock.ExpectExec("UPDATE .user_conversation. SET .removed_ts.=.,.state_ver.=state_ver\\+1,.updated_ts.=. WHERE uid=\\? AND conv_id=\\?").
						WithArgs(1234, 1234, 42, 9).WillReturnResult(sqlmock.NewResult(0, 1))
					enqueue := mock.ExpectExec("INSERT INTO `conversation_sync_pending`").WithArgs(uint64(42), uint64(9))
					if scenario == "enqueue failure" {
						enqueue.WillReturnError(errors.New("queue unavailable"))
					} else {
						enqueue.WillReturnResult(sqlmock.NewResult(0, 1))
					}
				}
			}
			if scenario == "enqueue failure" {
				mock.ExpectRollback()
			} else {
				mock.ExpectCommit()
			}
			s := &friendService{db: db, nowMillis: func() int64 { return 1234 }, states: deleteStates{}, conversations: repo.NewConversationRepository(db), friends: repo.NewFriendRepository(db), personal: repo.NewUserConversationRepository(db), syncPending: repo.NewConversationSyncPendingRepository(db)}
			resp, err := s.delete(t.Context(), &pb.DeleteReq{Uid: 42, TargetUid: 99})
			if scenario == "enqueue failure" {
				if resp != nil || status.Code(err) != codes.Internal {
					t.Fatalf("expected failure: %v %v", resp, err)
				}
			} else if err != nil || resp.GetCode() != 0 {
				t.Fatalf("delete: %v %v", resp, err)
			}
			if err := mock.ExpectationsWereMet(); err != nil {
				t.Fatal(err)
			}
		})
	}
}
