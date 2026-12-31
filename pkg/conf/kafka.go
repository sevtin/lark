package conf

import (
	"time"

	"github.com/IBM/sarama"
)

type KafkaProducer struct {
	// MaxMessageBytes 为单条消息字节上限；0沿用Sarama默认值。
	MaxMessageBytes int        `yaml:"max_message_bytes"`
	Idempotent      bool       `yaml:"idempotent"`
	Address         []string   `yaml:"address"`
	Topic           string     `yaml:"topic"` //生成 主题
	Sasl            *KafkaSasl `yaml:"sasl"`
	Partitioner     int        `yaml:"partitioner"`
	KafkaVersion    string     `yaml:"kafka_version"`
}

// KafkaConsumer configures a consumer group using automatic offset commits.
type KafkaConsumer struct {
	Address            []string      `yaml:"address"`
	Topic              []string      `yaml:"topic"`
	GroupID            string        `yaml:"group_id"`
	Sasl               *KafkaSasl    `yaml:"sasl"`
	KafkaVersion       string        `yaml:"kafka_version"`
	OffsetsInitial     int64         `yaml:"offsets_initial"`      // -1: newest, -2: oldest; only used without a committed offset.
	Assignor           string        `yaml:"assignor"`             // sticky, roundrobin, range.
	AutoCommitInterval time.Duration `yaml:"auto_commit_interval"` // For example, "1s" in YAML.
	ReturnErrors       bool          `yaml:"return_errors"`
}

type KafkaSasl struct {
	Enable   bool   `yaml:"enable"`
	User     string `yaml:"user"`
	Password string `yaml:"password"`
}

// SetDefaults fills unspecified values without overwriting explicit settings.
func (k *KafkaConsumer) SetDefaults() {
	if k.KafkaVersion == "" {
		k.KafkaVersion = sarama.DefaultVersion.String()
	}
	if k.OffsetsInitial == 0 {
		k.OffsetsInitial = sarama.OffsetOldest
	}
	if k.Assignor == "" {
		k.Assignor = sarama.RangeBalanceStrategyName
	}
	if k.AutoCommitInterval == 0 {
		k.AutoCommitInterval = time.Second
	}
}

type KafkaMonitor struct {
	Address      []string   `yaml:"address"`
	KafkaVersion string     `yaml:"kafka_version"`
	Sasl         *KafkaSasl `yaml:"sasl"`
}
