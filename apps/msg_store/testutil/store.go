// Package testutil 在隔离消息库中执行真实消息事务，省略 Kafka 和正文缓存。
package testutil

import (
	"context"

	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protoreflect"
	"gorm.io/gorm"
	"lark/pkg/msgpolicy"
	mq "lark/pkg/proto/pb_mq"

	"lark/apps/msg_store/internal/service"
	"lark/domain/cache"
	"lark/domain/query"
	"lark/domain/repo"
)

// 每次跳过两个位置，确保测试能发现把 SEQ 当成消息数量的实现。
type sparseSequence struct{}

func (sparseSequence) NextAfter(_ context.Context, _ string, floor int64) (int64, error) {
	return floor + 3, nil
}

type emptyCache struct{ cache.MessageCache }

func (emptyCache) Delete(context.Context, uint64, uint64) error { return nil }

type Store struct{ *service.Store }

func (s *Store) Apply(ctx context.Context, command *mq.MsgCommand) error {
	command = proto.Clone(command).(*mq.MsgCommand)
	req, _, _ := msgpolicy.RequestOf(command)
	epoch, err := s.State.Epoch(ctx)
	if err != nil {
		return err
	}
	req.ProtoReflect().Set(req.ProtoReflect().Descriptor().Fields().ByName("expected_server_epoch"), protoreflect.ValueOfString(epoch))
	return s.Store.Apply(ctx, command)
}
func NewStore(db *gorm.DB) *Store {
	return &Store{service.NewStore(service.Dependencies{
		DB:           db,
		Changes:      repo.NewMessageChangeRepository(db),
		State:        repo.NewServiceStateRepository(db),
		Counts:       query.NewMessageCountQuery(db),
		MessageCache: emptyCache{},
		Reads:        repo.NewMessageReadStateRepository(db),
		Messages:     repo.NewMessageRepository(db),
		Heads:        repo.NewMessageCommitHeadRepository(db),
		Rules:        repo.NewMessageUserRuleRepository(db),
		Deletes:      repo.NewMessageUserDeleteRepository(db),
		Receipts:     repo.NewMessageRequestReceiptRepository(db),
		Outbox:       repo.NewMessageOutboxRepository(db),
		SyncPending:  repo.NewConversationSyncPendingRepository(db),
		Sequences:    &service.Sequences{Messages: sparseSequence{}, Events: sparseSequence{}},
	})}
}
