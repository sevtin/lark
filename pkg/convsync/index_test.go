package convsync

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	"gorm.io/driver/mysql"
	"gorm.io/gorm"
	"lark/domain/po"
	"lark/domain/repo"
	dto "lark/pkg/proto/dto_group"
)

type pendingRows struct {
	repo.ConversationSyncPendingRepository
	tx      *gorm.DB
	deleted bool
}

func (r *pendingRows) OldestAge(context.Context) (time.Duration, bool, error) { return 0, true, nil }
func (r *pendingRows) TakeTx(_ context.Context, tx *gorm.DB, limit int) ([]*po.ConversationSyncPending, error) {
	r.tx = tx
	if limit != projectionBatchSize {
		return nil, errors.New("unbounded pending batch")
	}
	return []*po.ConversationSyncPending{{Uid: 42, ConvId: 9}}, nil
}
func (r *pendingRows) DeleteTx(_ context.Context, tx *gorm.DB, rows []*po.ConversationSyncPending) error {
	if tx != r.tx || len(rows) != 1 {
		return errors.New("pending removal outside batch transaction")
	}
	r.deleted = true
	return nil
}

type batchClock struct {
	repo.ConversationSyncClockRepository
	tx       *gorm.DB
	advanced bool
}

func (r *batchClock) LockTx(_ context.Context, tx *gorm.DB) (*dto.ConversationSyncPosition, error) {
	r.tx = tx
	return &dto.ConversationSyncPosition{Revision: 3}, nil
}
func (r *batchClock) AdvanceTx(_ context.Context, tx *gorm.DB, revision uint64) error {
	if tx != r.tx || revision != 4 {
		return errors.New("clock advanced outside batch transaction")
	}
	r.advanced = true
	return nil
}

type batchChanges struct {
	repo.ConversationSyncChangeRepository
	clock *batchClock
	fail  error
}

func (r batchChanges) UpsertTx(_ context.Context, tx *gorm.DB, rows []*po.ConversationSyncChange) error {
	if tx != r.clock.tx || len(rows) != 1 || rows[0].Revision != 4 || rows[0].ConvId != 9 || rows[0].Uid != 42 {
		return errors.New("change lost its owner, revision or transaction")
	}
	return r.fail
}
func TestProjectCommitsOrRollsBackOneOwnedBatch(t *testing.T) {
	for _, test := range []struct {
		name   string
		failed bool
	}{{"commit", false}, {"rollback", true}} {
		t.Run(test.name, func(t *testing.T) {
			failed := test.failed
			raw, mock, err := sqlmock.New()
			if err != nil {
				t.Fatal(err)
			}
			defer raw.Close()
			db, err := gorm.Open(mysql.New(mysql.Config{Conn: raw, SkipInitializeWithVersion: true}), &gorm.Config{SkipDefaultTransaction: true})
			if err != nil {
				t.Fatal(err)
			}
			pending, clock := new(pendingRows), new(batchClock)
			change := batchChanges{clock: clock}
			failure := errors.New("index unavailable")
			if failed {
				change.fail = failure
			}
			mock.ExpectBegin()
			if failed {
				mock.ExpectRollback()
			} else {
				mock.ExpectCommit()
			}
			index := &Index{DB: db, Pending: pending, Clock: clock, Changes: change}
			count, err := index.Project(t.Context())
			if failed {
				if !errors.Is(err, failure) || count != 0 || pending.deleted || clock.advanced {
					t.Fatalf("failed batch advanced state: %d %v", count, err)
				}
			} else if err != nil || count != 1 || !pending.deleted || !clock.advanced {
				t.Fatalf("batch not committed: %d %v", count, err)
			}
			if err := mock.ExpectationsWereMet(); err != nil {
				t.Fatal(err)
			}
		})
	}
}
