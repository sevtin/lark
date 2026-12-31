package repo

import (
	"context"
	"errors"
	"regexp"
	"strings"
	"testing"

	"lark/pkg/common/xmysql"

	"github.com/DATA-DOG/go-sqlmock"
	driver "github.com/go-sql-driver/mysql"
	"gorm.io/driver/mysql"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"lark/domain/po"
)

func userRepositoryDB(t *testing.T) (*gorm.DB, sqlmock.Sqlmock) {
	t.Helper()
	pool, mock, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	db, err := gorm.Open(mysql.New(mysql.Config{Conn: pool, SkipInitializeWithVersion: true}), &gorm.Config{
		DisableAutomaticPing:   true,
		SkipDefaultTransaction: true,
		Logger:                 logger.Default.LogMode(logger.Silent),
	})
	if err != nil {
		_ = pool.Close()
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := mock.ExpectationsWereMet(); err != nil {
			t.Error(err)
		}
		_ = pool.Close()
	})
	return db, mock
}

func repositoryTransaction(t *testing.T, db *gorm.DB, mock sqlmock.Sqlmock) *gorm.DB {
	t.Helper()
	mock.ExpectBegin()
	tx, err := xmysql.BeginTx(context.Background(), db)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		mock.ExpectRollback()
		if err := xmysql.Rollback(tx); err != nil {
			t.Error(err)
		}
	})
	return tx
}

func TestAccountQueriesUseCredentialAndIdentityProjections(t *testing.T) {
	db, mock := userRepositoryDB(t)
	repository := NewUserAccountRepository(db)
	mock.ExpectQuery(regexp.QuoteMeta("SELECT `uid` FROM `user_account` WHERE deleted_ts = 0 AND account_id = ? LIMIT ?")).
		WithArgs("alice", 1).WillReturnRows(sqlmock.NewRows([]string{"uid"}).AddRow(int64(9007199254740993)))
	account, err := repository.Find(t.Context(), "", "", "alice")
	if err != nil || account.GetUid() != 9007199254740993 {
		t.Fatalf("identity query failed: %v, %v", account, err)
	}
	tx := repositoryTransaction(t, db, mock)
	mock.ExpectQuery(regexp.QuoteMeta("SELECT `password_hash`,`user_status` FROM `user_account` WHERE uid = ? AND deleted_ts = 0 LIMIT ?")).
		WithArgs(account.Uid, 1).WillReturnRows(sqlmock.NewRows([]string{"password_hash", "user_status"}).AddRow("hash", 0))
	credential, err := repository.CredentialTx(t.Context(), tx, account.Uid)
	if err != nil || credential.GetPasswordHash() != "hash" || credential.UserStatus != 0 {
		t.Fatalf("credential projection failed: %v", err)
	}
	mock.ExpectQuery(regexp.QuoteMeta("SELECT `uid` FROM `user_account` WHERE uid = ? AND deleted_ts = 0 LIMIT ? FOR UPDATE")).
		WithArgs(account.Uid, 1).WillReturnRows(sqlmock.NewRows([]string{"uid"}).AddRow(account.Uid))
	if err := repository.LockTx(t.Context(), tx, account.Uid); err != nil {
		t.Fatal(err)
	}
}

func TestAccountErrorsIdentifyFailedOperation(t *testing.T) {
	db, mock := userRepositoryDB(t)
	tx := repositoryTransaction(t, db, mock)
	repository := NewUserAccountRepository(db)
	phoneConflict := &driver.MySQLError{
		Number: 1062, Message: "Duplicate entry for key user_account.uniq_phone",
	}
	mock.ExpectExec("INSERT INTO `user_account`").WillReturnError(phoneConflict)
	if err := repository.CreateTx(t.Context(), tx, &po.UserAccount{UID: 1}); !errors.Is(err, ErrConflict) || !errors.Is(err, phoneConflict) || !strings.Contains(err.Error(), "phone already exists") {
		t.Fatalf("phone conflict was not identified: %v", err)
	}
	accountConflict := &driver.MySQLError{
		Number: 1062, Message: "Duplicate entry for key user_account.uniq_account_id",
	}
	mock.ExpectExec("UPDATE `user_account`").WillReturnError(accountConflict)
	if err := repository.SetAccountIDTx(t.Context(), tx, 1, "alice", 10); !errors.Is(err, ErrConflict) || !errors.Is(err, accountConflict) || !strings.Contains(err.Error(), "account_id already exists") {
		t.Fatalf("account ID conflict was not identified: %v", err)
	}
	mock.ExpectExec("UPDATE `user_account`").WillReturnError(accountConflict)
	if err := repository.SetAccountID(t.Context(), 1, "alice", 10); !errors.Is(err, ErrConflict) || !errors.Is(err, accountConflict) {
		t.Fatalf("nontransactional account ID conflict lost its cause: %v", err)
	}
	collision := &driver.MySQLError{Number: 1062, Message: "Duplicate entry for key PRIMARY"}
	mock.ExpectExec("INSERT INTO `user_account`").WillReturnError(collision)
	if err := repository.CreateTx(t.Context(), tx, &po.UserAccount{UID: 1}); errors.Is(err, ErrConflict) || !errors.Is(err, collision) {
		t.Fatalf("primary key collision was incorrectly treated as a business conflict: %v", err)
	}
	failure := errors.New("connection unavailable")
	mock.ExpectQuery("SELECT `password_hash`").WillReturnError(failure)
	if _, err := repository.PasswordTx(t.Context(), tx, 1); !errors.Is(err, failure) || !strings.Contains(err.Error(), "query password hash") {
		t.Fatalf("query failure lost its operation or cause: %v", err)
	}
}

func TestUserQueryNotFoundPreservesDomainAndDatabaseCauses(t *testing.T) {
	cases := []struct {
		name string
		read func(*gorm.DB) error
	}{
		{"account", func(db *gorm.DB) error {
			_, err := NewUserAccountRepository(db).Find(t.Context(), "", "", "unknown")
			return err
		}},
		{"profile", func(db *gorm.DB) error {
			_, err := NewUserProfileRepository(db).Get(t.Context(), 1)
			return err
		}},
		{"config", func(db *gorm.DB) error {
			_, err := NewUserConfigRepository(db).Get(t.Context(), 1)
			return err
		}},
		{"session", func(db *gorm.DB) error {
			_, err := NewUserSessionRepository(db).FindRefresh(t.Context(), "unknown", 10)
			return err
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			db, mock := userRepositoryDB(t)
			mock.ExpectQuery("SELECT").WillReturnRows(sqlmock.NewRows([]string{"uid"}))
			err := tc.read(db)
			if !errors.Is(err, ErrNotFound) || !errors.Is(err, gorm.ErrRecordNotFound) {
				t.Fatalf("missing domain or database not-found cause: %v", err)
			}
		})
	}
}

func TestAccountCreateTxReceivesAutoIncrementUID(t *testing.T) {
	db, mock := userRepositoryDB(t)
	tx := repositoryTransaction(t, db, mock)
	mock.ExpectExec("INSERT INTO `user_account`").
		WillReturnResult(sqlmock.NewResult(100000, 1))
	account := &po.UserAccount{PasswordHash: "hash"}
	if err := NewUserAccountRepository(db).CreateTx(t.Context(), tx, account); err != nil {
		t.Fatal(err)
	}
	if account.UID != 100000 {
		t.Fatalf("expected generated UID 100000, got %d", account.UID)
	}
}

func TestAccountTransactionMethodsRejectMissingTx(t *testing.T) {
	db, _ := userRepositoryDB(t)
	repository := NewUserAccountRepository(db)
	if err := repository.SetPasswordTx(t.Context(), nil, 42, "hash", 10); !errors.Is(err, xmysql.ErrNoTransaction) {
		t.Fatalf("transaction method silently used a pool: %v", err)
	}
}

func TestProfileContactOnlyReadsActiveAccountContactColumns(t *testing.T) {
	query := "SELECT `account_id`,`country_code`,`phone` FROM `user_account` WHERE uid = ? AND deleted_ts = 0 AND user_status = 0 LIMIT ?"
	for _, phone := range []any{"13812345678", nil} {
		db, mock := userRepositoryDB(t)
		mock.ExpectQuery(regexp.QuoteMeta(query)).WithArgs(int64(42), 1).
			WillReturnRows(sqlmock.NewRows([]string{"account_id", "country_code", "phone"}).AddRow("alice", "+86", phone))
		contact, err := NewUserAccountRepository(db).ProfileContact(t.Context(), 42)
		if err != nil || contact.AccountId != "alice" || contact.CountryCode != "+86" {
			t.Fatalf("contact projection: %v %v", contact, err)
		}
		if phone == nil && contact.Phone != "" {
			t.Fatal("unbound phone must be empty")
		}
	}
}
