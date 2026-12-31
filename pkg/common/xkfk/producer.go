package xkfk

import (
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"sync"

	"github.com/IBM/sarama"
	"google.golang.org/protobuf/proto"

	"lark/pkg/conf"
)

type Producer struct {
	topic     string
	producer  sarama.SyncProducer
	closeOnce sync.Once
}

const (
	NewHashPartitioner    = iota // 哈希分区
	ManualPartitioner            // 手动分区
	RoundRobinPartitioner        // 轮询分区
)

func NewProducer(cfg *conf.KafkaProducer) (*Producer, error) {
	if cfg == nil || len(cfg.Address) == 0 || strings.TrimSpace(cfg.Topic) == "" {
		return nil, errors.New("kafka producer addresses and topic are required")
	}
	for _, address := range cfg.Address {
		if strings.TrimSpace(address) == "" {
			return nil, errors.New("kafka producer address is empty")
		}
	}
	config := sarama.NewConfig()
	if cfg.MaxMessageBytes > 0 {
		config.Producer.MaxMessageBytes = cfg.MaxMessageBytes
	}
	config.Producer.Return.Successes = true // Required by SyncProducer.
	config.Producer.RequiredAcks = sarama.WaitForAll
	config.Producer.Retry.Max = 10
	if cfg.Idempotent {
		config.Producer.Idempotent = true
		config.Net.MaxOpenRequests = 1
	}
	if cfg.KafkaVersion != "" {
		version, err := sarama.ParseKafkaVersion(cfg.KafkaVersion)
		if err != nil {
			return nil, fmt.Errorf("parse kafka producer version: %w", err)
		}
		config.Version = version
	}
	if cfg.Sasl != nil && cfg.Sasl.Enable {
		config.Net.SASL.Enable = true
		config.Net.SASL.User = cfg.Sasl.User
		config.Net.SASL.Password = cfg.Sasl.Password
	}

	switch cfg.Partitioner {
	case NewHashPartitioner:
		config.Producer.Partitioner = sarama.NewHashPartitioner
	case ManualPartitioner:
		config.Producer.Partitioner = sarama.NewManualPartitioner
	case RoundRobinPartitioner:
		config.Producer.Partitioner = sarama.NewRoundRobinPartitioner
	default:
		return nil, fmt.Errorf("unknown kafka producer partitioner %d", cfg.Partitioner)
	}

	producer, err := sarama.NewSyncProducer(cfg.Address, config)
	if err != nil {
		return nil, fmt.Errorf("create kafka producer: %w", err)
	}
	return &Producer{topic: cfg.Topic, producer: producer}, nil
}

func (p *Producer) EnQueue(m proto.Message, key string) (int32, int64, error) {
	if p == nil {
		return -1, -1, errors.New("kafka producer is nil")
	}
	return p.EnQueueTopic(p.topic, m, key)
}

// EnQueueTopic 复用当前生产者向指定topic发送Protobuf消息，不修改默认topic。
func (p *Producer) EnQueueTopic(topic string, m proto.Message, key string) (int32, int64, error) {
	if m == nil || !m.ProtoReflect().IsValid() {
		return -1, -1, errors.New("kafka protobuf message is nil")
	}
	buf, err := proto.Marshal(m)
	if err != nil {
		return -1, -1, err
	}
	return p.pushBufferTopic(topic, buf, key)
}

func (p *Producer) Push(m any, key string) (int32, int64, error) {
	buf, err := json.Marshal(m)
	if err != nil {
		return -1, -1, err
	}
	return p.PushBuffer(buf, key)
}

func (p *Producer) PushBuffer(buf []byte, key string) (int32, int64, error) {
	if p == nil {
		return -1, -1, errors.New("kafka producer is nil")
	}
	return p.pushBufferTopic(p.topic, buf, key)
}

func (p *Producer) pushBufferTopic(topic string, buf []byte, key string) (int32, int64, error) {
	if p == nil || p.producer == nil {
		return -1, -1, errors.New("kafka producer is nil")
	}
	if strings.TrimSpace(topic) == "" {
		return -1, -1, errors.New("kafka producer topic is empty")
	}
	message := &sarama.ProducerMessage{Topic: topic, Value: sarama.ByteEncoder(buf)}
	if key != "" {
		message.Key = sarama.StringEncoder(key)
	}
	return p.producer.SendMessage(message)
}

// Close releases the producer. The caller must stop and wait for senders first.
func (p *Producer) Close() {
	if p == nil || p.producer == nil {
		return
	}
	p.closeOnce.Do(func() {
		if err := p.producer.Close(); err != nil {
			slog.Warn("close kafka producer", "error", err)
		}
	})
}
