package xmysql

import (
	"database/sql"
	"errors"
	"testing"

	"github.com/DATA-DOG/go-sqlmock"
	"gorm.io/driver/mysql"
	"gorm.io/gorm"
)

func transactionDB(t *testing.T) (*gorm.DB, sqlmock.Sqlmock) {
	t.Helper()
	pool, mock, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	db, err := gorm.Open(mysql.New(mysql.Config{Conn: pool, SkipInitializeWithVersion: true}), &gorm.Config{
		DisableAutomaticPing: true,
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

func TestExplicitTransactionCommitAndDeferredRollback(t *testing.T) {
	db, mock := transactionDB(t)
	mock.ExpectBegin()
	tx, err := BeginTx(t.Context(), db)
	if err != nil {
		t.Fatal(err)
	}
	if tx.Statement.Context != t.Context() {
		t.Fatal("transaction did not inherit the request context")
	}
	mock.ExpectCommit()
	if err := Commit(tx); err != nil {
		t.Fatal(err)
	}
	// An unconditional deferred rollback does not issue SQL after a commit.
	if err := Rollback(tx); !errors.Is(err, sql.ErrTxDone) {
		t.Fatalf("expected completed transaction: %v", err)
	}
}

func TestExplicitTransactionRollbackAndBeginFailure(t *testing.T) {
	db, mock := transactionDB(t)
	mock.ExpectBegin()
	tx, err := BeginTx(t.Context(), db)
	if err != nil {
		t.Fatal(err)
	}
	mock.ExpectRollback()
	if err := Rollback(tx); err != nil {
		t.Fatal(err)
	}
	failure := errors.New("cannot begin transaction")
	mock.ExpectBegin().WillReturnError(failure)
	if _, err := BeginTx(t.Context(), db); !errors.Is(err, failure) {
		t.Fatalf("begin failure was lost: %v", err)
	}
}
