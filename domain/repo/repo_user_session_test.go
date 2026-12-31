package repo

import (
	"errors"
	"regexp"
	"testing"

	"github.com/DATA-DOG/go-sqlmock"
)

func TestDeviceListDoesNotLoadTokenHashes(t *testing.T) {
	db, mock := userRepositoryDB(t)
	sessions := NewUserSessionRepository(db)
	query := "SELECT `session_id`,`device_id`,`platform`,`device_name`,`app_ver`,`login_ip`,`login_ts`,`active_ts` FROM `user_session` WHERE uid = ? AND deleted_ts = 0 AND revoked_ts = 0 AND expires_ts > ? ORDER BY active_ts DESC, session_id DESC"
	mock.ExpectQuery(regexp.QuoteMeta(query)).WithArgs(int64(42), int64(1000)).
		WillReturnRows(sqlmock.NewRows([]string{"session_id", "device_id", "platform"}).AddRow(99, "phone", 1))
	list, err := sessions.List(t.Context(), 42, 1000)
	if err != nil || len(list) != 1 || list[0].GetSessionId() != 99 {
		t.Fatalf("device projection failed: %v", err)
	}
}

func TestRevokeDeviceChecksOwnerWithoutFetchingRow(t *testing.T) {
	db, mock := userRepositoryDB(t)
	tx := repositoryTransaction(t, db, mock)
	mock.ExpectExec(regexp.QuoteMeta("UPDATE `user_session` SET `deleted_ts`=?,`expires_ts`=?,`refresh_token_hash`=?,`revoked_ts`=?,`token_ver`=token_ver + 1,`updated_ts`=? WHERE uid = ? AND session_id = ?")).
		WithArgs(int64(10), 0, nil, int64(10), int64(10), int64(42), int64(99)).WillReturnResult(sqlmock.NewResult(0, 0))
	if err := NewUserSessionRepository(db).RevokeTx(t.Context(), tx, 42, 99, 10, true); !errors.Is(err, ErrNotFound) {
		t.Fatalf("device belonging to another user was not rejected: %v", err)
	}
}
