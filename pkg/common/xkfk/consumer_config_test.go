package xkfk

import (
	"reflect"
	"testing"
	"time"

	"github.com/IBM/sarama"
	"gopkg.in/yaml.v3"

	"lark/pkg/conf"
)

func TestConsumerConfigDefaults(t *testing.T) {
	cfg := conf.KafkaConsumer{Address: []string{"localhost:9092"}, Topic: []string{"events"}, GroupID: "workers"}
	original := cfg
	config, err := consumerConfig(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(cfg, original) {
		t.Fatal("caller configuration was modified")
	}
	if config.Version != sarama.DefaultVersion || config.Consumer.Offsets.Initial != sarama.OffsetOldest ||
		config.Consumer.Offsets.AutoCommit.Interval != time.Second || !config.Consumer.Offsets.AutoCommit.Enable ||
		config.Consumer.Return.Errors || config.Consumer.Group.Rebalance.GroupStrategies[0].Name() != "range" {
		t.Fatalf("unexpected defaults: %+v", config.Consumer)
	}
}

func TestConsumerConfigYAML(t *testing.T) {
	var cfg conf.KafkaConsumer
	if err := yaml.Unmarshal([]byte(`
address: [localhost:9092]
topic: [events]
group_id: workers
kafka_version: "2.8.0"
offsets_initial: -1
assignor: roundrobin
auto_commit_interval: 500ms
return_errors: true
sasl:
  enable: true
  user: kafka-user
  password: kafka-password
`), &cfg); err != nil {
		t.Fatal(err)
	}
	config, err := consumerConfig(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(cfg.Address, []string{"localhost:9092"}) ||
		!reflect.DeepEqual(cfg.Topic, []string{"events"}) || cfg.GroupID != "workers" {
		t.Fatalf("unexpected connection configuration: %+v", cfg)
	}
	if config.Version != sarama.V2_8_0_0 || config.Consumer.Offsets.Initial != sarama.OffsetNewest ||
		!config.Consumer.Offsets.AutoCommit.Enable || config.Consumer.Offsets.AutoCommit.Interval != 500*time.Millisecond ||
		!config.Consumer.Return.Errors || config.Consumer.Group.Rebalance.GroupStrategies[0].Name() != "roundrobin" ||
		!config.Net.SASL.Enable || config.Net.SASL.User != "kafka-user" || config.Net.SASL.Password != "kafka-password" {
		t.Fatal("explicit YAML settings were not applied")
	}
	original := cfg
	cfg.SetDefaults()
	cfg.SetDefaults()
	if !reflect.DeepEqual(cfg, original) {
		t.Fatal("SetDefaults overwrote explicit settings")
	}
}

func TestConsumerConfigValidation(t *testing.T) {
	for _, tc := range []struct {
		name   string
		change func(*conf.KafkaConsumer)
	}{
		{"missing addresses", func(c *conf.KafkaConsumer) { c.Address = nil }},
		{"blank address", func(c *conf.KafkaConsumer) { c.Address = []string{" "} }},
		{"missing topics", func(c *conf.KafkaConsumer) { c.Topic = nil }},
		{"blank topic", func(c *conf.KafkaConsumer) { c.Topic = []string{" "} }},
		{"blank group", func(c *conf.KafkaConsumer) { c.GroupID = " " }},
		{"invalid version", func(c *conf.KafkaConsumer) { c.KafkaVersion = "invalid" }},
		{"invalid initial offset", func(c *conf.KafkaConsumer) { c.OffsetsInitial = 42 }},
		{"invalid assignor", func(c *conf.KafkaConsumer) { c.Assignor = "invalid" }},
		{"negative interval", func(c *conf.KafkaConsumer) { c.AutoCommitInterval = -time.Second }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg := conf.KafkaConsumer{Address: []string{"localhost:9092"}, Topic: []string{"events"}, GroupID: "workers"}
			tc.change(&cfg)
			config, err := consumerConfig(cfg)
			// Sarama constructors validate the converted configuration before connecting.
			if err == nil {
				err = config.Validate()
			}
			if err == nil {
				t.Fatal("invalid configuration was accepted")
			}
		})
	}
}
