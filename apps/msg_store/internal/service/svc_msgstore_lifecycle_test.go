package service

import (
	"context"
	"errors"
	"slices"
	"testing"

	"go.uber.org/fx/fxtest"

	"lark/apps/msg_store/internal/config"
	"lark/pkg/common/xkfk"
	"lark/pkg/conf"
	"lark/pkg/constant"
)

func TestLifecycleOpensOneConsumerForAllTopics(t *testing.T) {
	cfg := &config.Config{Consumer: conf.KafkaConsumer{
		GroupID: "msg_store",
		Topic: []string{
			constant.KafkaTopicMsg,
			constant.KafkaTopicMsgBatchForward,
			constant.KafkaTopicMsgFunding,
		},
	}}
	lifecycle := fxtest.NewLifecycle(t)
	opens := 0
	startupFailure := errors.New("broker unavailable")
	RegisterLifecycle(lifecycle, cfg, new(Store), nil, func(input *conf.KafkaConsumer, handler xkfk.ConsumerMessageHandler) (xkfk.ConsumerRunner, error) {
		opens++
		if input.GroupID != cfg.Consumer.GroupID || !slices.Equal(input.Topic, cfg.Consumer.Topic) || handler == nil {
			t.Fatalf("factory did not receive the shared subscription: %+v", input)
		}
		return nil, startupFailure
	})
	if opens != 0 {
		t.Fatal("consumer was opened before lifecycle startup")
	}
	if err := lifecycle.Start(context.Background()); !errors.Is(err, startupFailure) {
		t.Fatalf("startup failure was not propagated: %v", err)
	}
	if opens != 1 {
		t.Fatalf("opened %d consumers, want one shared consumer", opens)
	}
	lifecycle.RequireStop()
}
