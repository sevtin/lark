package service

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/IBM/sarama"
	"gorm.io/driver/mysql"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"lark/domain/cache"
	"lark/domain/po"
	"lark/domain/repo"
	"lark/pkg/constant"
)

type taskCache struct {
	cache.SocialQueryCache
	beforeErr error
}

func (c taskCache) Invalidate(context.Context, string) (string, error) { return "ticket", c.beforeErr }
func (taskCache) ScheduleDelete(context.Context, string, string) error { return nil }

type taskFailureRepo struct {
	repo.GroupMemberBatchRepository
	fail  func(context.Context) error
	claim func(context.Context) ([]*po.GroupMemberBatch, error)
}

func (r taskFailureRepo) Fail(ctx context.Context, _ uint64, _ uint64) error { return r.fail(ctx) }
func (r taskFailureRepo) ClaimTx(ctx context.Context, _ *gorm.DB, _ uint64) ([]*po.GroupMemberBatch, error) {
	return r.claim(ctx)
}

func taskDatabase(t *testing.T) (*gorm.DB, sqlmock.Sqlmock) {
	t.Helper()
	pool, mock, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	db, err := gorm.Open(mysql.New(mysql.Config{Conn: pool, SkipInitializeWithVersion: true}), &gorm.Config{DisableAutomaticPing: true, SkipDefaultTransaction: true, Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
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
func expectTaskDeadline(t *testing.T, ctx context.Context, max time.Duration) {
	t.Helper()
	deadline, ok := ctx.Deadline()
	if !ok || time.Until(deadline) > max {
		t.Fatalf("database operation has no bounded deadline: %v %v", deadline, ok)
	}
}
func TestMemberFailuresAreAcknowledgedEvenIfFailureRecordingFails(t *testing.T) {
	for _, persistErr := range []error{nil, errors.New("failure record unavailable")} {
		name := "recorded"
		if persistErr != nil {
			name = "not_recorded"
		}
		t.Run(name, func(t *testing.T) {
			db, mock := taskDatabase(t)
			mock.ExpectBegin().WillReturnError(errors.New("begin transaction unavailable"))
			called := false
			s := &groupService{nowMillis: func() int64 { return 1234 }, db: db, cache: taskCache{}, memberBatches: taskFailureRepo{fail: func(ctx context.Context) error {
				called = true
				expectTaskDeadline(t, ctx, 3*time.Second)
				return persistErr
			}}}
			err := s.consumeMemberBatch(context.Background(), constant.KafkaTopicGroupMember, &sarama.ConsumerMessage{Value: []byte("1")})
			if !called || err != nil {
				t.Fatalf("business error was returned to Kafka: %v", err)
			}
		})
	}
}
func TestMemberDispatcherDatabaseCallsHaveDeadline(t *testing.T) {
	db, mock := taskDatabase(t)
	mock.ExpectBegin()
	mock.ExpectCommit()
	s := &groupService{nowMillis: func() int64 { return 1234 }, db: db, memberBatches: taskFailureRepo{claim: func(ctx context.Context) ([]*po.GroupMemberBatch, error) {
		expectTaskDeadline(t, ctx, 5*time.Second)
		return nil, nil
	}}}
	if err := s.publishMemberBatches(context.Background(), nil); err != nil {
		t.Fatal(err)
	}
}

func TestMemberCacheFailureReturnsNilToKafka(t *testing.T) {
	called := false
	s := &groupService{nowMillis: func() int64 { return 1234 }, cache: taskCache{beforeErr: errors.New("cache unavailable")}, memberBatches: taskFailureRepo{fail: func(ctx context.Context) error {
		called = true
		expectTaskDeadline(t, ctx, 3*time.Second)
		return errors.New("database unavailable")
	}}}
	if err := s.consumeMemberBatch(context.Background(), constant.KafkaTopicGroupMember, &sarama.ConsumerMessage{Value: []byte("1")}); err != nil || !called {
		t.Fatalf("cache failure returned to Kafka: %v", err)
	}
}
