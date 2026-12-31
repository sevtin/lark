package service

import (
	"context"
	"fmt"
	"log/slog"
	"strconv"

	"github.com/IBM/sarama"
	"github.com/bytedance/sonic"
	"go.uber.org/fx"
	"google.golang.org/protobuf/proto"

	"lark/apps/conversation/internal/config"
	"lark/pkg/common/xkfk"
	"lark/pkg/constant"
	"lark/pkg/msgpolicy"
	mq "lark/pkg/proto/pb_mq"
	msg "lark/pkg/proto/pb_msg"
)

func (a *ConversationActivity) consume(ctx context.Context, topic string, record *sarama.ConsumerMessage) error {
	if topic != constant.KafkaTopicMsgStore {
		return fmt.Errorf("unexpected activity topic %s", topic)
	}
	envelope := new(mq.MQMessage)
	if err := proto.Unmarshal(record.Value, envelope); err != nil {
		return fmt.Errorf("decode conversation activity event: %w", err)
	}
	message := envelope.GetMsg()
	if message == nil || message.ConvId == 0 || string(record.Key) != strconv.FormatUint(message.ConvId, 10) {
		return fmt.Errorf("invalid conversation activity event identity")
	}
	var personal []uint64
	if message.MsgType == msg.MsgType_MSG_TYPE_OPERATION_TIP {
		tip := new(msg.OperationTipMsg)
		if err := sonic.Unmarshal(message.Body, tip); err != nil {
			return fmt.Errorf("decode conversation activity operation: %w", err)
		}
		if tip.Code != 0 || tip.Operation == msg.MsgOperation_MSG_OPERATION_MARK_READ ||
			tip.Operation == msg.MsgOperation_MSG_OPERATION_PIN || tip.Operation == msg.MsgOperation_MSG_OPERATION_UNPIN {
			return nil
		}
		if tip.Operation == msg.MsgOperation_MSG_OPERATION_DELETE {
			if len(envelope.TargetUids) != 1 || envelope.TargetUids[0] <= 0 {
				return fmt.Errorf("personal deletion lacks a single target")
			}
			personal = []uint64{uint64(envelope.TargetUids[0])}
		} else if message.VisibilityScope == msgpolicy.VisibilitySelectedMembers {
			var err error
			personal, err = positiveTargets(envelope.TargetUids)
			if err != nil {
				return err
			}
		}
	} else if message.VisibilityScope == msgpolicy.VisibilitySelectedMembers {
		var err error
		personal, err = positiveTargets(envelope.TargetUids)
		if err != nil {
			return err
		}
	}
	return a.Refresh(ctx, message.ConvId, personal)
}

func positiveTargets(targets []int64) ([]uint64, error) {
	if len(targets) == 0 {
		return nil, fmt.Errorf("restricted activity event has no targets")
	}
	seen := make(map[int64]bool, len(targets))
	uids := make([]uint64, 0, len(targets))
	for _, uid := range targets {
		if uid <= 0 {
			return nil, fmt.Errorf("restricted activity event has invalid target")
		}
		if !seen[uid] {
			seen[uid] = true
			uids = append(uids, uint64(uid))
		}
	}
	return uids, nil
}

func RegisterActivityLifecycle(lifecycle fx.Lifecycle, cfg *config.Config, activity *ConversationActivity, shutdown fx.Shutdowner, openConsumer xkfk.ConsumerGroupFactory) {
	var consumer xkfk.ConsumerRunner
	var cancel context.CancelFunc
	lifecycle.Append(fx.Hook{
		OnStart: func(context.Context) error {
			if len(cfg.Consumer.Topic) != 1 || cfg.Consumer.Topic[0] != constant.KafkaTopicMsgStore || cfg.Consumer.GroupID == "" {
				return fmt.Errorf("conversation activity requires a %s consumer group", constant.KafkaTopicMsgStore)
			}
			var err error
			consumer, err = openConsumer(&cfg.Consumer, activity.consume)
			if err != nil {
				return err
			}
			consumeCtx, stop := context.WithCancel(context.Background())
			cancel = stop
			consumer.StartContext(consumeCtx)
			go func() {
				<-consumer.Done()
				if consumeCtx.Err() == nil {
					slog.Error("conversation activity consumer stopped", "error", consumer.Err())
					_ = shutdown.Shutdown(fx.ExitCode(1))
				}
			}()
			return nil
		},
		OnStop: func(ctx context.Context) error {
			if consumer == nil {
				return nil
			}
			cancel()
			done := make(chan struct{})
			go func() { consumer.Close(); close(done) }()
			select {
			case <-done:
				return nil
			case <-ctx.Done():
				return ctx.Err()
			}
		},
	})
}
