package di

import (
	"context"

	"go.uber.org/fx"
	"gorm.io/gorm"
	"seqb"

	"lark/apps/msg_store/internal/config"
	"lark/apps/msg_store/internal/service"
	"lark/domain/cache"
	"lark/domain/query"
	"lark/domain/repo"
	"lark/pkg/common/xdi"
	"lark/pkg/common/xkfk"
	"lark/pkg/common/xsnowflake"
	"lark/pkg/convsync"
	"lark/pkg/eventwire"
)

func NewApp(cfg *config.Config, options ...fx.Option) *fx.App {
	sequenceMysql := cfg.Mysql
	sequenceMysql.Replicas = nil
	base := []fx.Option{
		fx.Supply(cfg),
		xdi.KafkaConsumerGroup(),
		xdi.KafkaProducer(cfg.Producer),
		xdi.Mysql(cfg.Mysql),
		xdi.NamedMysql("sequence", sequenceMysql),
		xdi.Redis(cfg.Redis),
		fx.Provide(
			convsync.NewIndex,
			repo.NewMessageRepository,
			repo.NewMessageChangeRepository,
			cache.NewMessageCache,
			repo.NewMessageCommitHeadRepository,
			repo.NewMessageRequestReceiptRepository,
			repo.NewServiceStateRepository,
			repo.NewMessageUserRuleRepository,
			repo.NewMessageReadStateRepository,
			query.NewMessageCountQuery,
			repo.NewMessageOutboxRepository,
			repo.NewConversationSyncPendingRepository,
			repo.NewMessagePinRepository,
			repo.NewMessageUserDeleteRepository,
			fx.Annotate(newSequences, fx.ParamTags("", `name:"sequence"`)),
			func(producer *xkfk.Producer) service.Publisher { return producer },
			func(producer *xkfk.Producer) eventwire.Publisher { return producer },
			fx.Annotate(eventwire.NewSender, fx.As(new(eventwire.Notifier))),
			service.NewStore,
		),
		fx.Invoke(func(lifecycle fx.Lifecycle, bodies cache.MessageCache) {
			lifecycle.Append(fx.Hook{OnStop: func(context.Context) error {
				bodies.Close()
				return nil
			}})
		}),
		fx.Invoke(initialize, convsync.RegisterLifecycle, service.RegisterLifecycle),
	}
	return fx.New(append(base, options...)...)
}
func initialize(cfg *config.Config) error { return xsnowflake.NewSnowflake(cfg.Node) }
func newSequences(lifecycle fx.Lifecycle, db *gorm.DB) *service.Sequences {
	result := new(service.Sequences)
	var messages, events *seqb.Allocator
	lifecycle.Append(fx.Hook{
		OnStart: func(ctx context.Context) error {
			// The named sequence pool is independent of message transactions.
			cfg := seqb.DefaultConfig()
			cfg.Mode = seqb.ModeStrict
			cfg.Namespace = "msg-store-message"
			cfg.BlockSize = 1
			cfg.PrefetchThreshold = 0
			var err error
			messages, err = seqb.New(ctx, db, nil, cfg)
			if err != nil {
				return err
			}
			cfg.Namespace = "msg-store-event"
			events, err = seqb.New(ctx, db, nil, cfg)
			if err != nil {
				messages.Close()
				messages = nil
				return err
			}
			result.Messages = messages
			result.Events = events
			return nil
		},
		OnStop: func(context.Context) error {
			if events != nil {
				events.Close()
			}
			if messages != nil {
				messages.Close()
			}
			return nil
		},
	})
	return result
}
