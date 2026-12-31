package xkfk

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/IBM/sarama"

	"lark/pkg/conf"
)

type KafkaMonitor struct {
	client    sarama.Client
	admin     sarama.ClusterAdmin
	closeOnce sync.Once
}

func NewKafkaMonitor(cfg *conf.KafkaMonitor) (*KafkaMonitor, error) {
	if cfg == nil {
		return nil, errors.New("kafka monitor config is nil")
	}
	config := sarama.NewConfig()
	if cfg.KafkaVersion != "" {
		version, err := sarama.ParseKafkaVersion(cfg.KafkaVersion)
		if err != nil {
			return nil, fmt.Errorf("parse kafka monitor version: %w", err)
		}
		config.Version = version
	}

	if cfg.Sasl != nil && cfg.Sasl.Enable {
		config.Net.SASL.Enable = true
		config.Net.SASL.User = cfg.Sasl.User
		config.Net.SASL.Password = cfg.Sasl.Password
	}

	client, err := sarama.NewClient(cfg.Address, config)
	if err != nil {
		return nil, fmt.Errorf("failed to create Kafka client: %w", err)
	}

	admin, err := sarama.NewClusterAdminFromClient(client)
	if err != nil {
		_ = client.Close()
		return nil, fmt.Errorf("failed to create Kafka cluster admin: %w", err)
	}

	return &KafkaMonitor{client: client, admin: admin}, nil
}

func (km *KafkaMonitor) Close() {
	if km == nil || km.admin == nil {
		return
	}
	km.closeOnce.Do(func() {
		_ = km.admin.Close()
	})
}

// WaitUntilTopicConsumedContext waits for the offsets present at entry.
// Later writes do not move the target. Cancellation interrupts polling; in-flight
// broker requests remain bounded by Sarama's network timeouts.
func (km *KafkaMonitor) WaitUntilTopicConsumedContext(ctx context.Context, topic, groupID string) error {
	if km == nil || km.client == nil || km.admin == nil {
		return errors.New("kafka monitor is not initialized")
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	partitions, err := km.client.Partitions(topic)
	if err != nil {
		return fmt.Errorf("get partitions: %w", err)
	}
	targets := make(map[int32]int64, len(partitions))
	for _, partition := range partitions {
		if err := ctx.Err(); err != nil {
			return err
		}
		target, err := km.client.GetOffset(topic, partition, sarama.OffsetNewest)
		if err != nil {
			return fmt.Errorf("get offset for partition %d: %w", partition, err)
		}
		if target != 0 {
			targets[partition] = target
		}
	}
	request := map[string][]int32{topic: partitions}
	for len(targets) > 0 {
		if err := ctx.Err(); err != nil {
			return err
		}
		response, err := km.admin.ListConsumerGroupOffsets(groupID, request)
		if err != nil {
			return fmt.Errorf("get consumer offsets: %w", err)
		}
		if response == nil {
			return errors.New("empty consumer offset response")
		}
		if response.Err != sarama.ErrNoError {
			return response.Err
		}
		for partition, target := range targets {
			block := response.GetBlock(topic, partition)
			if block == nil {
				return fmt.Errorf("missing consumer offset for partition %d", partition)
			}
			if block.Err != sarama.ErrNoError {
				return block.Err
			}
			if block.Offset < -1 {
				return fmt.Errorf("invalid consumer offset %d for partition %d", block.Offset, partition)
			}
			if block.Offset >= target {
				delete(targets, partition)
			}
		}
		if len(targets) == 0 {
			return nil
		}
		timer := time.NewTimer(2 * time.Second)
		select {
		case <-ctx.Done():
			timer.Stop()
			return ctx.Err()
		case <-timer.C:
		}
	}
	return nil
}
