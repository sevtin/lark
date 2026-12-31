package ws

import (
	"runtime/debug"
	"time"

	"github.com/gorilla/websocket"
)

func (c *Client) readLoop() {
	defer func() {
		if r := recover(); r != nil {
			c.hub.logger.Warn(r, string(debug.Stack()))
		}
		c.closeConnection()
	}()

	c.conn.SetReadLimit(c.hub.settings.maxMessageSize)
	_ = c.conn.SetReadDeadline(time.Now().Add(c.hub.settings.pongTimeout))
	c.conn.SetPongHandler(func(string) error {
		return c.conn.SetReadDeadline(time.Now().Add(c.hub.settings.pongTimeout))
	})

	for c.readNextMessage() {
	}
}

// readNextMessage 完成一次“读取 -> 控制消息处理 -> 协议解码 -> 分发”。
// 返回 false 表示读循环应结束，连接清理由 readLoop 的 defer 统一执行。
func (c *Client) readNextMessage() bool {
	_, payload, err := c.conn.ReadMessage()
	if err != nil {
		if !c.closed.Load() && websocket.IsUnexpectedCloseError(err, websocket.CloseNormalClosure, websocket.CloseGoingAway, websocket.CloseNoStatusReceived) {
			c.hub.logger.Warnw("websocket read failed", "error", err)
		}
		return false
	}
	if c.closed.Load() {
		return false
	}
	// 终止通知正在发送时继续消费套接字，但不再接纳新的业务消息。
	if c.closing.Load() || len(payload) == 0 {
		return true
	}
	// 应用短文本控制消息与 JSON 业务消息分开处理。
	switch string(payload) {
	case METHOD_PING:
		c.sendShared(pongMessage)
		return true
	case METHOD_PONG:
		_ = c.conn.SetReadDeadline(time.Now().Add(c.hub.settings.pongTimeout))
		return true
	case METHOD_CLOSE:
		return false
	}

	stream := new(Stream)
	if err := stream.decode(payload); err != nil {
		c.hub.logger.Warnw("websocket decode failed", "error", err)
		return true
	}

	c.hub.dispatcher.enqueueInbound(&Message{Client: c, Stream: stream})
	return true
}
