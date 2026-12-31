package xkfk

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/IBM/sarama"
	"gopkg.in/yaml.v3"

	"lark/pkg/conf"
)

func TestMonitorWithDefaultConfig(t *testing.T) {
	broker := sarama.NewMockBroker(t, 0)
	defer broker.Close()
	broker.SetHandlerByMap(map[string]sarama.MockResponse{
		"ApiVersionsRequest": sarama.NewMockApiVersionsResponse(t).SetApiKeys([]sarama.ApiVersionsResponseKey{
			{ApiKey: 3, MinVersion: 0, MaxVersion: 9}, // Metadata used by client and admin initialization.
		}),
		"MetadataRequest": sarama.NewMockMetadataResponse(t).
			SetController(broker.BrokerID()).SetBroker(broker.Addr(), broker.BrokerID()),
	})
	monitor, err := NewKafkaMonitor(&conf.KafkaMonitor{Address: []string{broker.Addr()}})
	if err != nil {
		t.Fatal(err)
	}
	defer monitor.Close()
}

type monitorTargetClient struct {
	monitorClient
	target int64
}

func (c monitorTargetClient) GetOffset(string, int32, int64) (int64, error) {
	return c.target, nil
}

func TestMonitorWithoutCommittedOffset(t *testing.T) {
	for _, tc := range []struct {
		name   string
		target int64
		want   error
	}{
		{"empty partition", 0, nil},
		{"waiting for first commit", 10, context.DeadlineExceeded},
	} {
		t.Run(tc.name, func(t *testing.T) {
			monitor := &KafkaMonitor{
				client: monitorTargetClient{target: tc.target},
				admin:  monitorAdmin{offset: -1},
			}
			ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
			defer cancel()
			if err := monitor.WaitUntilTopicConsumedContext(ctx, "topic", "new-group"); !errors.Is(err, tc.want) {
				t.Fatalf("error = %v, want %v", err, tc.want)
			}
		})
	}
}

func TestMonitorVersionFromYAML(t *testing.T) {
	broker := sarama.NewMockBroker(t, 0)
	defer broker.Close()
	broker.SetHandlerByMap(map[string]sarama.MockResponse{
		"ApiVersionsRequest": sarama.NewMockApiVersionsResponse(t).SetApiKeys([]sarama.ApiVersionsResponseKey{
			{ApiKey: 3, MinVersion: 0, MaxVersion: 9}, // Metadata used by client and admin initialization.
		}),
		"MetadataRequest": sarama.NewMockMetadataResponse(t).
			SetController(broker.BrokerID()).SetBroker(broker.Addr(), broker.BrokerID()),
	})
	for _, tc := range []struct {
		version string
		want    sarama.KafkaVersion
		invalid bool
	}{
		{"0.11.0.0", sarama.V0_11_0_0, false},
		{"4.0.0", sarama.V4_0_0_0, false},
		{"invalid", sarama.KafkaVersion{}, true},
	} {
		t.Run(tc.version, func(t *testing.T) {
			var cfg conf.KafkaMonitor
			if err := yaml.Unmarshal([]byte("kafka_version: "+tc.version), &cfg); err != nil {
				t.Fatal(err)
			}
			cfg.Address = []string{broker.Addr()}
			monitor, err := NewKafkaMonitor(&cfg)
			if monitor != nil {
				defer monitor.Close()
			}
			if tc.invalid {
				if err == nil {
					t.Fatal("invalid version from YAML was ignored")
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if monitor.client.Config().Version != tc.want {
				t.Fatalf("version = %s, want %s", monitor.client.Config().Version, tc.want)
			}
		})
	}
}
