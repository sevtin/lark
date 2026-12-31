package ws

import (
	"testing"
	"time"

	"lark/pkg/conf"
)

func TestHeartbeatSettingsClampUnsafeConfiguredPeriods(t *testing.T) {
	settings := newHubSettings(&conf.WsServer{PongWait: 300, PingPeriod: 500, WriteWait: 500})
	if settings.pingInterval != 100*time.Millisecond || settings.writeTimeout != 100*time.Millisecond {
		t.Fatalf("heartbeat safety headroom was not enforced: %+v", settings)
	}
}

func TestNilSettingsProvideCompleteDefaultBudgets(t *testing.T) {
	settings := newHubSettings(nil)
	want := hubSettings{
		maxConnections: WS_DEFAULT_MAX_CONNECTIONS,
		maxQueuedBytes: 1024 * 1024, maxQueuedMessages: WS_WRITE_MAX_MESSAGE_CHAN_SIZE,
		maxMessageSize: WS_READ_MAX_MESSAGE_BUFFER_SIZE,
		writeTimeout:   WS_WRITE_WAIT, pongTimeout: WS_PONG_WAIT, pingInterval: WS_PING_PERIOD,
		readBufferSize: WS_READ_BUFFER_SIZE, writeBufferSize: WS_WRITE_BUFFER_SIZE,
		readQueueSize: WS_CHAN_SERVER_READ_MESSAGE_SIZE,
	}
	if settings != want {
		t.Fatalf("nil configuration budgets=%+v, want %+v", settings, want)
	}
}
