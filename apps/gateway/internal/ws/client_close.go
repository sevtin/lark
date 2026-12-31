package ws

import "time"

func (c *Client) closeConnection() {
	c.closeOnce.Do(func() {
		c.closing.Store(true)
		c.closed.Store(true)
		c.cancelCloseDeadline()
		// Conn.Close 可与读写并发调用，并立即解除二者的阻塞。
		// Gorilla 的 SetWriteDeadline 属于写操作，不得与专用写入协程并发执行。
		if c.conn != nil {
			_ = c.conn.Close()
		}
		c.signalWriter()
		c.hub.liveConnections.Delete(c)
		if c.connectionReserved {
			c.hub.releaseConnection()
		}
		if !tryEnqueue(c.hub, c.hub.unregisterQueue, c) {
			c.hub.sessions.unregister(c)
		}
	})
}

// Close 停止接收业务消息、丢弃待发数据，并通过终止消息槽发送 CLOSE；清理受总写入超时限制。
func (c *Client) Close() {
	c.closeWithMessage(closeMessage)
}

// closeWithMessage 立即将会话设为离线，由唯一写入协程发送终止通知后关闭连接。
// 通知不受普通队列限制，总截止时间涵盖排队和连接 I/O。
func (c *Client) closeWithMessage(message *outboundMessage) {
	deadline := time.Now().Add(c.hub.settings.writeTimeout)
	if c.conn == nil {
		c.closeConnection()
		return
	}
	c.sendMu.Lock()
	if !c.closing.CompareAndSwap(false, true) || c.closed.Load() {
		c.sendMu.Unlock()
		return
	}
	// 定时器任务与关闭流程共用接纳锁；除非取消成功阻止回调启动，否则由回调调用 Done。
	if !c.hub.admitTask() {
		c.sendMu.Unlock()
		c.closeConnection()
		return
	}
	c.closeTimer = time.AfterFunc(time.Until(deadline), func() {
		defer c.hub.workerGroup.Done()
		c.closeConnection()
	})
	c.discardPendingLocked()
	c.terminalMessage = message
	c.sendMu.Unlock()
	c.signalWriter()
}

// cancelCloseDeadline 释放定时器资源和任务计数。
// Stop 不等待正在运行的回调，避免回调关闭同一连接时死锁；此时由回调返回时释放计数。
func (c *Client) cancelCloseDeadline() {
	c.sendMu.Lock()
	timer := c.closeTimer
	c.closeTimer = nil
	c.sendMu.Unlock()
	if timer != nil && timer.Stop() {
		c.hub.workerGroup.Done()
	}
}
