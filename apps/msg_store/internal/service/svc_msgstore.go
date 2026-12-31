package service

import (
	"context"
	"crypto/rand"
	"io"

	"go.uber.org/fx"
	"google.golang.org/protobuf/proto"
	"gorm.io/gorm"

	"lark/domain/cache"
	"lark/domain/query"
	"lark/domain/repo"
	"lark/pkg/common/xsnowflake"
	"lark/pkg/eventwire"
	"lark/pkg/utils"
)

type Publisher interface {
	EnQueue(message proto.Message, key string) (int32, int64, error)
}

type SequenceAllocator interface {
	NextAfter(ctx context.Context, key string, after int64) (int64, error)
}

type Dependencies struct {
	fx.In
	Producer       Publisher
	EventPublisher eventwire.Publisher
	Events         eventwire.Notifier
	DB             *gorm.DB
	MessageCache   cache.MessageCache
	Messages       repo.MessageRepository
	Heads          repo.MessageCommitHeadRepository
	Receipts       repo.MessageRequestReceiptRepository
	Rules          repo.MessageUserRuleRepository
	Reads          repo.MessageReadStateRepository
	Counts         query.MessageCountQuery
	Outbox         repo.MessageOutboxRepository
	Changes        repo.MessageChangeRepository
	State          repo.ServiceStateRepository
	SyncPending    repo.ConversationSyncPendingRepository
	Pins           repo.MessagePinRepository
	Deletes        repo.MessageUserDeleteRepository
	Sequences      *Sequences
}
type Sequences struct {
	Messages SequenceAllocator
	Events   SequenceAllocator
}
type Store struct {
	fundingSlots   chan struct{}
	newID          func() uint64
	nowMillis      func() int64
	leaseRandom    io.Reader
	producer       Publisher
	eventPublisher eventwire.Publisher
	events         eventwire.Notifier
	DB             *gorm.DB
	MessageCache   cache.MessageCache
	Messages       repo.MessageRepository
	Heads          repo.MessageCommitHeadRepository
	Receipts       repo.MessageRequestReceiptRepository
	Rules          repo.MessageUserRuleRepository
	Reads          repo.MessageReadStateRepository
	Counts         query.MessageCountQuery
	Outbox         repo.MessageOutboxRepository
	Changes        repo.MessageChangeRepository
	State          repo.ServiceStateRepository
	SyncPending    repo.ConversationSyncPendingRepository
	Pins           repo.MessagePinRepository
	Deletes        repo.MessageUserDeleteRepository
	Sequences      *Sequences
}

func NewStore(d Dependencies) *Store {
	return &Store{
		fundingSlots:   make(chan struct{}, fundingConsumerConcurrency),
		newID:          func() uint64 { return uint64(xsnowflake.NewSnowflakeID()) },
		nowMillis:      utils.NowMillis,
		leaseRandom:    rand.Reader,
		producer:       d.Producer,
		eventPublisher: d.EventPublisher,
		events:         d.Events,
		DB:             d.DB,
		MessageCache:   d.MessageCache,
		Messages:       d.Messages,
		Heads:          d.Heads,
		Receipts:       d.Receipts,
		Rules:          d.Rules,
		Reads:          d.Reads,
		Counts:         d.Counts,
		Outbox:         d.Outbox,
		Changes:        d.Changes,
		State:          d.State,
		SyncPending:    d.SyncPending,
		Pins:           d.Pins,
		Deletes:        d.Deletes,
		Sequences:      d.Sequences,
	}
}
