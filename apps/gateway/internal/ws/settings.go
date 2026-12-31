package ws

import (
	"runtime"
	"time"

	"lark/pkg/conf"
)

// hubSettings 是 Hub 组件共享的实例级生效配置。
type hubSettings struct {
	maxConnections    int64
	maxQueuedBytes    int64
	maxQueuedMessages int
	maxMessageSize    int64
	writeTimeout      time.Duration
	pongTimeout       time.Duration
	pingInterval      time.Duration
	readBufferSize    int
	writeBufferSize   int
	readQueueSize     int
}

func newHubSettings(config *conf.WsServer) hubSettings {
	if config == nil {
		config = new(conf.WsServer)
	}
	pongTimeout := millisecondsOrDefault(config.PongWait, WS_PONG_WAIT)
	writeTimeout := millisecondsOrDefault(config.WriteWait, WS_WRITE_WAIT)
	pingInterval := millisecondsOrDefault(config.PingPeriod, WS_PING_PERIOD)
	if pingInterval <= 0 || pingInterval >= pongTimeout {
		pingInterval = WS_PING_PERIOD
	}
	// 即使超时较短，也要为实际写入和响应预留时间。
	pingInterval = min(pingInterval, pongTimeout/3)
	writeTimeout = min(writeTimeout, pongTimeout/3)

	return hubSettings{
		maxConnections:    int64(positiveOrDefault(config.MaxConnections, WS_DEFAULT_MAX_CONNECTIONS)),
		maxQueuedBytes:    positiveOrDefault(config.MaxPendingBytesPerClient, int64(1024*1024)),
		maxQueuedMessages: positiveOrDefault(config.ChanClientSendMessage, WS_WRITE_MAX_MESSAGE_CHAN_SIZE),
		maxMessageSize:    int64(positiveOrDefault(config.MaxMessageSize, WS_READ_MAX_MESSAGE_BUFFER_SIZE)),
		writeTimeout:      writeTimeout,
		pongTimeout:       pongTimeout,
		pingInterval:      pingInterval,
		readBufferSize:    positiveOrDefault(config.ReadBufferSize, WS_READ_BUFFER_SIZE),
		writeBufferSize:   positiveOrDefault(config.WriteBufferSize, WS_WRITE_BUFFER_SIZE),
		readQueueSize:     positiveOrDefault(config.ChanServerReadMessage, WS_CHAN_SERVER_READ_MESSAGE_SIZE),
	}
}

// 配置仅在构造时转换一次，运行期间组件共享不可变的生效值。
func positiveOrDefault[T ~int | ~int64](value, fallback T) T {
	if value <= 0 {
		return fallback
	}
	return value
}

func millisecondsOrDefault(value int, fallback time.Duration) time.Duration {
	// maxMilliseconds 是可以转换为 time.Duration 的最大毫秒值。
	const maxMilliseconds = int64((1<<63 - 1) / time.Millisecond)
	if value <= 0 || int64(value) > maxMilliseconds {
		return fallback
	}
	return time.Duration(value) * time.Millisecond
}

func messageWorkerCount() int {
	return min(WS_MAX_CONSUMER_SIZE, max(WS_MIN_CONSUMER_SIZE, runtime.GOMAXPROCS(0)*WS_CONSUMERS_PER_CPU))
}

func lifecycleWorkerCount() int {
	return min(WS_MAX_LIFECYCLE_WORKER_SIZE, max(WS_MIN_LIFECYCLE_WORKER_SIZE, runtime.GOMAXPROCS(0)*WS_LIFECYCLE_WORKERS_PER_CPU))
}
