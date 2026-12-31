package repo

import (
	"context"
	"errors"
	"regexp"
	"testing"

	"github.com/DATA-DOG/go-sqlmock"
	"lark/pkg/common/xmysql"
)

func TestSocialWritesRejectMissingTransaction(t *testing.T) {
	db, _ := userRepositoryDB(t)
	ctx := context.Background()
	checks := map[string]func() error{
		"friend": func() error { return NewFriendRepository(db).UpdateTx(ctx, nil, 1, 2, map[string]any{"remark": ""}) },
		"block": func() error {
			return NewUserBlockRepository(db).UpdateTx(ctx, nil, 1, 2, map[string]any{"deleted_ts": 0})
		},
		"friend request": func() error { return NewFriendRequestRepository(db).UpdateTx(ctx, nil, 1, map[string]any{"status": 1}) },
		"group request": func() error {
			return NewGroupRequestRepository(db).UpdateTx(ctx, nil, 1, 2, map[string]any{"status": 1})
		},
		"config": func() error {
			return NewGroupConfigRepository(db).UpdateTx(ctx, nil, 1, map[string]any{"search_enabled": false})
		},
		"notice": func() error { return NewGroupNoticeRepository(db).UpdateTx(ctx, nil, 1, map[string]any{"content": ""}) },
		"personal": func() error {
			return NewUserConversationRepository(db).UpdateTx(ctx, nil, 1, 2, map[string]any{"role": 0})
		},
		"conversation": func() error {
			return NewConversationRepository(db).UpdateTx(ctx, nil, 1, map[string]any{"conv_status": 1})
		},
		"member": func() error {
			return NewConversationMemberRepository(db).UpdateTx(ctx, nil, 1, 2, map[string]any{"member_status": 2})
		},
		"state": func() error { _, err := NewUserListStateRepository(db).AdvanceTx(ctx, nil, 1, 1, 10); return err },
	}
	for name, check := range checks {
		t.Run(name, func(t *testing.T) {
			if err := check(); !errors.Is(err, xmysql.ErrNoTransaction) {
				t.Fatalf("nil tx fell back to pool: %v", err)
			}
		})
	}
}
func TestFriendDeltaPreservesDeletionAndOwnerBoundary(t *testing.T) {
	db, mock := userRepositoryDB(t)
	tx := repositoryTransaction(t, db, mock)
	// An incremental request must return another user's deletion only within the requested owner's rows.
	query := "SELECT relation_id,uid,friend_uid,conv_id,remark,source,ver,created_ts,updated_ts,deleted_ts FROM `friend` WHERE uid=? AND (ver>? OR (ver=? AND friend_uid>?)) ORDER BY ver,friend_uid LIMIT ?"
	mock.ExpectQuery(regexp.QuoteMeta(query)).WithArgs(7, 3, 3, 9, 51).WillReturnRows(sqlmock.NewRows([]string{"uid", "friend_uid", "ver", "deleted_ts"}).AddRow(7, 10, 4, 123))
	rows, err := NewFriendRepository(db).ChangesTx(context.Background(), tx, 7, 3, 9, false, 50)
	if err != nil || len(rows) != 1 || rows[0].Uid != 7 || rows[0].DeletedTs != 123 {
		t.Fatalf("lost deletion/owner projection: %v %v", rows, err)
	}
}
