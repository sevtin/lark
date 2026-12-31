package repo

import (
	"regexp"
	"testing"

	"github.com/DATA-DOG/go-sqlmock"
)

func TestConfigQueriesOnlySelectRequiredSettings(t *testing.T) {
	db, mock := userRepositoryDB(t)
	repository := NewUserConfigRepository(db)
	mock.ExpectQuery(regexp.QuoteMeta("SELECT `allow_phone_search`,`allow_account_id_search` FROM `user_config` WHERE uid = ? AND deleted_ts = 0 LIMIT ?")).
		WithArgs(int64(42), 1).WillReturnRows(sqlmock.NewRows([]string{"allow_phone_search", "allow_account_id_search"}).AddRow(false, true))
	policy, err := repository.SearchPolicy(t.Context(), 42)
	if err != nil || policy.GetAllowPhoneSearch() || !policy.GetAllowAccountIdSearch() {
		t.Fatalf("privacy projection failed: %v", err)
	}
	mock.ExpectQuery(regexp.QuoteMeta("SELECT `friend_policy`,`allow_phone_search`,`allow_account_id_search`,`notify_enabled`,`notify_preview` FROM `user_config` WHERE uid = ? AND deleted_ts = 0 LIMIT ?")).
		WithArgs(int64(42), 1).WillReturnRows(sqlmock.NewRows([]string{"friend_policy", "allow_phone_search", "allow_account_id_search", "notify_enabled", "notify_preview"}).AddRow(0, false, true, false, false))
	config, err := repository.Get(t.Context(), 42)
	if err != nil || config.GetNotifyEnabled() || config.GetFriendPolicy() != 0 {
		t.Fatalf("configuration zero values were lost: %v", err)
	}
}
