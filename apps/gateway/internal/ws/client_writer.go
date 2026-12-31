package ws

import (
	"runtime/debug"
	"time"

	"github.com/gorilla/websocket"
)

// startWriter 为连接启动唯一写协程。所有数据帧、心跳和终止通知都由它串行写入。
func (c *Client) startWriter() {
	c.writerOnce.Do(func() {
		if !c.hub.startTask(c.writeLoop) {
			c.closeConnection()
		}
	})
}

// writeLoop 是连接的唯一写入者。慢连接只会挂起自己的协程，不会占用其他连接的写能力。
func (c *Client) writeLoop() {
	defer func() {
		if recovered := recover(); recovered != nil {
			c.hub.logger.Error("websocket writer panic:", recovered, string(debug.Stack()))
		}
		c.closeConnection()
	}()

	var batch [WS_WRITE_BATCH_SIZE]*outboundMessage
	for {
		select {
		case <-c.hub.stop:
			return
		case <-c.writeReady:
		}

		for {
			n := c.takeWriteBatch(&batch)
			if n == 0 {
				if c.closed.Load() {
					return
				}
				break
			}
			if !c.writeBatch(batch[:n]) {
				clear(batch[:n])
				return
			}
			clear(batch[:n])
		}
	}
}

func (c *Client) writeBatch(messages []*outboundMessage) bool {
	if err := c.conn.SetWriteDeadline(time.Now().Add(c.hub.settings.writeTimeout)); err != nil {
		if !c.closed.Load() {
			c.hub.logger.Warnw("websocket write deadline failed", "error", err)
		}
		return false
	}
	for _, message := range messages {
		if c.closing.Load() && !message.closeAfterWrite {
			continue
		}
		if !c.writeMessage(message) || message.closeAfterWrite {
			return false
		}
	}
	return true
}

func (c *Client) writeMessage(message *outboundMessage) bool {
	var err error
	if frame := message.frame(); frame != nil {
		err = c.conn.WritePreparedMessage(frame)
	} else {
		err = c.conn.WriteMessage(websocket.TextMessage, message.payload)
	}
	if err != nil {
		if !c.closed.Load() {
			c.hub.logger.Warnw("websocket write failed", "error", err)
		}
		return false
	}
	return true
}
