package ws

import (
	"sync"
	"sync/atomic"
	"time"

	"github.com/gorilla/websocket"
)

// Client 管理单个连接及其生命周期和发送状态；连接读写由 Hub 的受管任务执行。
type Client struct {
	closeOnce          sync.Once
	writerOnce         sync.Once
	hub                *Hub
	conn               *websocket.Conn
	key                ClientKey
	sessionID          uint64
	sendMu             sync.Mutex
	sendQueue          outboundQueue
	terminalMessage    *outboundMessage
	closeTimer         *time.Timer // 计入 workerGroup，由 sendMu 保护
	writeReady         chan struct{}
	queuedBytes        int64
	connectionReserved bool
	closing            atomic.Bool
	closed             atomic.Bool
}

func newClient(hub *Hub, conn *websocket.Conn, userID int64, platform int32) *Client {
	return &Client{
		hub:        hub,
		conn:       conn,
		key:        newClientKey(userID, platform),
		sessionID:  hub.nextSessionID.Add(1),
		writeReady: make(chan struct{}, 1),
	}
}

func (c *Client) UID() int64 {
	return c.key.UserID
}

func (c *Client) startReader() {
	if !c.hub.startTask(c.readLoop) {
		c.closeConnection()
	}
}

func (c *Client) isOnline() bool {
	// 所有关闭入口先设置 closing；closed 仅表示资源已进入最终清理。
	return !c.closing.Load()
}
