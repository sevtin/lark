package ws

import (
	"sync"
	"sync/atomic"

	"lark/pkg/conf"

	"github.com/gorilla/websocket"
	"go.uber.org/zap"
)

// Hub 协调连接接纳、消息投递和组件关闭。
type Hub struct {
	logger          *zap.SugaredLogger
	settings        hubSettings
	sessions        *sessionManager
	dispatcher      *messageDispatcher
	heartbeat       *heartbeatWheel
	snapshots       clientSnapshots
	upgrader        websocket.Upgrader
	writeBufferPool sync.Pool // WebSocket 写缓冲区，仅在写入期间借用

	registrations   *registrationScheduler
	registerQueue   chan *Client
	unregisterQueue chan *Client // 由 Client.closeConnection 提交

	runOnce         sync.Once
	stopOnce        sync.Once
	lifecycleMu     sync.RWMutex // 协调任务接纳与关闭
	workerGroup     sync.WaitGroup
	stopping        atomic.Bool
	stop            chan struct{}
	done            chan struct{}
	liveConnections sync.Map     // 所有已升级连接，含待注册连接
	connectionCount atomic.Int64 // 已升级及正在建立的连接数
	nextSessionID   atomic.Uint64
}

func NewHub(config *conf.WsServer, onMessage MessageCallback) *Hub {
	settings := newHubSettings(config)
	h := &Hub{
		logger:          zap.NewNop().Sugar(),
		settings:        settings,
		stop:            make(chan struct{}),
		done:            make(chan struct{}),
		registerQueue:   make(chan *Client, settings.maxConnections),
		unregisterQueue: make(chan *Client, settings.maxConnections),
	}
	h.registrations = newRegistrationScheduler(h)
	h.sessions = newSessionManager(h)
	h.dispatcher = newMessageDispatcher(h, onMessage, settings.readQueueSize, messageWorkerCount())
	heartbeatTick := min(WS_HEARTBEAT_TICK, settings.pingInterval)
	heartbeatSlots := max(1, int(settings.pingInterval/heartbeatTick))
	h.heartbeat = newHeartbeatWheel(h, heartbeatSlots, heartbeatTick)
	// 空闲连接共享写缓冲区，控制帧由各连接的唯一写协程准备。
	h.upgrader = websocket.Upgrader{
		ReadBufferSize:    settings.readBufferSize,
		WriteBufferSize:   settings.writeBufferSize,
		WriteBufferPool:   &h.writeBufferPool,
		HandshakeTimeout:  settings.writeTimeout,
		EnableCompression: false,
		Error:             writeUpgradeError,
	}
	return h
}

func (h *Hub) reserveConnection() bool {
	for {
		if h.stopping.Load() {
			return false
		}
		current := h.connectionCount.Load()
		if current >= h.settings.maxConnections {
			return false
		}
		if h.connectionCount.CompareAndSwap(current, current+1) {
			return true
		}
	}
}

func (h *Hub) releaseConnection() {
	h.connectionCount.Add(-1)
}

func (h *Hub) Run() {
	h.runOnce.Do(func() {
		h.startLifecycleWorkers()
		h.heartbeat.start()
		h.dispatcher.start()
	})
}

func (h *Hub) IsOnline(userID int64, platform int32) (ok bool) {
	client, ok := h.sessions.load(newClientKey(userID, platform))
	return ok && client.isOnline()
}

func (h *Hub) OnlineConnections() int {
	return h.sessions.count()
}
