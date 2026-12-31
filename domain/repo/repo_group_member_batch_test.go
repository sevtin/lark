package repo

import (
	"errors"
	"regexp"
	"testing"

	"github.com/DATA-DOG/go-sqlmock"

	"lark/pkg/common/xmysql"
)

func TestGroupBatchWritesRequireExplicitTransaction(t *testing.T) {
	db, _ := userRepositoryDB(t)
	ctx := t.Context()
	batch := NewGroupMemberBatchRepository(db)
	_, claimErr := batch.ClaimTx(ctx, nil, 1)
	_, lockErr := batch.LockTx(ctx, nil, 1)
	_, memberErr := NewConversationMemberRepository(db).FindStatusesTx(ctx, nil, 1, []uint64{1})
	_, stateErr := NewUserListStateRepository(db).AdvanceManyTx(ctx, nil, []uint64{1}, 2, 1)
	for _, err := range []error{
		batch.CreateManyTx(ctx, nil, nil), claimErr, lockErr, batch.CompleteTx(ctx, nil, 1, nil, 1), stateErr, memberErr,
		NewConversationMemberRepository(db).UpsertManyTx(ctx, nil, nil),
		NewUserConversationRepository(db).UpsertManyTx(ctx, nil, nil),
		NewConversationSyncPendingRepository(db).EnqueueManyTx(ctx, nil, nil, 1),
	} {
		if !errors.Is(err, xmysql.ErrNoTransaction) {
			t.Fatalf("missing transaction accepted: %v", err)
		}
	}
}
func TestCountActiveAccountsFiltersDeletedAndDoesNotReadProfiles(t *testing.T) {
	db, mock := userRepositoryDB(t)
	mock.ExpectQuery(regexp.QuoteMeta("SELECT count(*) FROM `user_account` WHERE uid IN (?,?) AND deleted_ts=0 AND user_status=0")).WithArgs(uint64(1), uint64(2)).WillReturnRows(sqlmock.NewRows([]string{"count"}).AddRow(1))
	count, err := NewUserAccountRepository(db).CountActive(t.Context(), []uint64{1, 2})
	if err != nil || count != 1 {
		t.Fatalf("active account count: %d %v", count, err)
	}
}
