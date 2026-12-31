package xmysql

import (
	"context"
	"errors"
	"github.com/DATA-DOG/go-sqlmock"
	"testing"
	"time"
)

func TestDatabaseClockUsesCurrentTransactionConnection(t *testing.T) {
	db, mock := transactionDB(t)
	pool, _ := db.DB()
	pool.SetMaxOpenConns(1)
	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	mock.ExpectBegin()
	tx, err := BeginReadOnlyTx(ctx, db)
	if err != nil {
		t.Fatal(err)
	}
	mock.ExpectQuery("SELECT CAST").WillReturnRows(sqlmock.NewRows([]string{"now_ms"}).AddRow(1234567890123))
	now, err := NowMillis(ctx, tx)
	if err != nil || now != 1234567890123 {
		t.Fatalf("database time: %d %v", now, err)
	}
	mock.ExpectCommit()
	if err := Commit(tx); err != nil {
		t.Fatal(err)
	}
}
func TestDatabaseClockAndSnapshotRejectMissingConnection(t *testing.T) {
	if _, err := NowMillis(t.Context(), nil); !errors.Is(err, ErrNoTransaction) {
		t.Fatal(err)
	}
	if _, err := BeginReadOnlyTx(t.Context(), nil); !errors.Is(err, ErrNoTransaction) {
		t.Fatal(err)
	}
}
