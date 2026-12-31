package repo

import (
	"github.com/DATA-DOG/go-sqlmock"
	"regexp"
	"testing"
)

func TestBatchMemberAccessOnlyReturnsActiveRequestedMemberships(t *testing.T) {
	db, mock := userRepositoryDB(t)
	query := "SELECT conv_id,member_uid,role,admin_rights,banned_rights,banned_until_ts,min_visible_seq,clear_seq AS member_clear_seq,alias,join_ver FROM `conversation_member` WHERE conv_id IN (?,?) AND member_uid=? AND member_status=0"
	mock.ExpectQuery(regexp.QuoteMeta(query)).WithArgs(8, 9, 42).WillReturnRows(sqlmock.NewRows([]string{"conv_id", "member_uid", "alias"}).AddRow(8, 42, "群昵称"))
	rows, err := NewConversationMemberRepository(db).FindAccess(t.Context(), []uint64{8, 9}, 42)
	if err != nil || len(rows) != 1 || rows[0].ConvId != 8 || rows[0].MemberUid != 42 {
		t.Fatalf("rows=%v err=%v", rows, err)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}
func TestBatchFriendQueryKeepsDirectionAndFiltersDeleted(t *testing.T) {
	db, mock := userRepositoryDB(t)
	query := "SELECT uid,friend_uid,remark FROM `friend` WHERE deleted_ts=0 AND ((uid=? AND friend_uid IN (?,?)) OR (friend_uid=? AND uid IN (?,?)))"
	mock.ExpectQuery(regexp.QuoteMeta(query)).WithArgs(42, 43, 44, 42, 43, 44).WillReturnRows(sqlmock.NewRows([]string{"uid", "friend_uid", "remark"}).AddRow(43, 42, "接收方备注"))
	rows, err := NewFriendRepository(db).FindSending(t.Context(), 42, []uint64{43, 44})
	if err != nil || len(rows) != 1 || rows[0].Uid != 43 || rows[0].FriendUid != 42 || rows[0].Remark != "接收方备注" {
		t.Fatalf("rows=%v err=%v", rows, err)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}
func TestBatchWriteRepositoriesRejectNilTransactions(t *testing.T) {
	db, _ := userRepositoryDB(t)
	calls := []func() error{
		func() error {
			_, err := NewMessageCommitHeadRepository(db).LockManyTx(t.Context(), nil, nil)
			return err
		},
		func() error { return NewMessageCommitHeadRepository(db).AdvanceManyTx(t.Context(), nil, nil) },
		func() error { return NewMessageRequestReceiptRepository(db).CreateManyTx(t.Context(), nil, nil) },
		func() error {
			_, err := NewMessageRequestReceiptRepository(db).FindForwardTx(t.Context(), nil, 42, nil)
			return err
		},
		func() error { return NewMessageReadStateRepository(db).IncrementSenderCountsTx(t.Context(), nil, nil) },
		func() error { return NewMessageOutboxRepository(db).CreateManyTx(t.Context(), nil, nil) },
		func() error {
			return NewConversationSyncPendingRepository(db).EnqueueConversationsTx(t.Context(), nil, nil)
		},
	}
	for _, call := range calls {
		if call() == nil {
			t.Fatal("nil transaction accepted")
		}
	}
}
