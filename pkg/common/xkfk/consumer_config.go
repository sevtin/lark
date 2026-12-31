package xkfk

import (
	"errors"
	"fmt"
	"strings"

	"github.com/IBM/sarama"

	"lark/pkg/conf"
)

// consumerConfig converts a copy so applying defaults does not mutate the caller.
func consumerConfig(cfg conf.KafkaConsumer) (*sarama.Config, error) {
	cfg.SetDefaults()
	if len(cfg.Address) == 0 || strings.TrimSpace(cfg.GroupID) == "" || len(cfg.Topic) == 0 {
		return nil, errors.New("invalid kafka consumer group configuration")
	}
	for _, address := range cfg.Address {
		if strings.TrimSpace(address) == "" {
			return nil, errors.New("kafka consumer address is empty")
		}
	}
	for _, topic := range cfg.Topic {
		if strings.TrimSpace(topic) == "" {
			return nil, errors.New("kafka consumer topic is empty")
		}
	}
	config := sarama.NewConfig()
	if cfg.Sasl != nil && cfg.Sasl.Enable {
		config.Net.SASL.Enable = true
		config.Net.SASL.User = cfg.Sasl.User
		config.Net.SASL.Password = cfg.Sasl.Password
	}
	version, err := sarama.ParseKafkaVersion(cfg.KafkaVersion)
	if err != nil {
		return nil, fmt.Errorf("parse kafka consumer version: %w", err)
	}
	config.Version = version
	config.Consumer.Offsets.Initial = cfg.OffsetsInitial
	config.Consumer.Return.Errors = cfg.ReturnErrors
	config.Consumer.Offsets.AutoCommit.Interval = cfg.AutoCommitInterval
	switch cfg.Assignor {
	case sarama.StickyBalanceStrategyName:
		config.Consumer.Group.Rebalance.GroupStrategies = []sarama.BalanceStrategy{sarama.NewBalanceStrategySticky()}
	case sarama.RoundRobinBalanceStrategyName:
		config.Consumer.Group.Rebalance.GroupStrategies = []sarama.BalanceStrategy{sarama.NewBalanceStrategyRoundRobin()}
	case sarama.RangeBalanceStrategyName:
		config.Consumer.Group.Rebalance.GroupStrategies = []sarama.BalanceStrategy{sarama.NewBalanceStrategyRange()}
	default:
		return nil, fmt.Errorf("unknown kafka consumer assignor %q", cfg.Assignor)
	}

	return config, nil
}
