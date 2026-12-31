package ws

import (
	"strconv"
	"testing"
	"time"

	"lark/pkg/conf"
)

func TestSettingsNormalizeTimeoutsWithoutOverflow(t *testing.T) {
	invalid := []int{0, -1}
	if strconv.IntSize == 64 {
		invalid = append(invalid, int(^uint(0)>>1))
	}
	for _, milliseconds := range invalid {
		settings := newHubSettings(&conf.WsServer{
			WriteWait: milliseconds, PongWait: milliseconds, PingPeriod: milliseconds,
		})
		if settings.writeTimeout != WS_WRITE_WAIT || settings.pongTimeout != WS_PONG_WAIT || settings.pingInterval != WS_PING_PERIOD {
			t.Fatalf("invalid timeout %d did not use defaults: %+v", milliseconds, settings)
		}
	}
	config := &conf.WsServer{MaxConnections: 7, WriteWait: 10, PongWait: 90, PingPeriod: 20}
	settings := newHubSettings(config)
	config.MaxConnections = 999
	config.PongWait = 1
	if settings.maxConnections != 7 || settings.writeTimeout != 10*time.Millisecond || settings.pongTimeout != 90*time.Millisecond || settings.pingInterval != 20*time.Millisecond {
		t.Fatalf("configuration was not copied into instance settings: %+v", settings)
	}
}
