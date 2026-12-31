package ws

func (c *Client) Send(message []byte) bool {
	// 返回 true 仅表示调用 Send 时客户端在线，不代表消息已入队、写入连接或被对端确认。
	// Send 不复制载荷或构建帧；队列锁繁忙、队列满或载荷超限时立即丢弃，不断开连接。
	// 调用后，载荷归异步发送流程所有，调用方不得修改或复用该字节切片。
	online := c.isOnline()
	if !online || len(message) == 0 {
		return online
	}
	if c.tryLockSend(len(message)) {
		// 只有队列接纳后才分配消息；过载和锁争用路径不产生消息对象垃圾。
		c.enqueueLocked(newOutboundMessage(message))
		c.sendMu.Unlock()
		c.signalWriter()
	}
	return online
}

// tryLockSend 校验生命周期、队列数量和字节预算。成功时调用方持有 sendMu，必须解锁。
func (c *Client) tryLockSend(payloadSize int) bool {
	if !c.isOnline() {
		return false
	}
	// 提前拒绝超大载荷，避免其进入客户端队列。
	if int64(payloadSize) > c.hub.settings.maxQueuedBytes {
		return false
	}
	if !c.sendMu.TryLock() {
		return false
	}
	if !c.isOnline() {
		c.sendMu.Unlock()
		return false
	}
	if int64(payloadSize) > c.hub.settings.maxQueuedBytes-c.queuedBytes || c.sendQueue.Len() >= c.hub.settings.maxQueuedMessages {
		c.sendMu.Unlock()
		return false
	}
	return true
}

// enqueueLocked 仅在 tryLockSend 成功后调用；锁内队列容量和字节预算已通过校验。
func (c *Client) enqueueLocked(message *outboundMessage) {
	c.sendQueue.Push(message, c.hub.settings.maxQueuedMessages)
	c.queuedBytes += int64(len(message.payload))
}

// sendShared 非阻塞地接纳不可变消息，返回是否实际入队，不表示已送达。
func (c *Client) sendShared(message *outboundMessage) bool {
	if message == nil || len(message.payload) == 0 || !c.tryLockSend(len(message.payload)) {
		return false
	}
	c.enqueueLocked(message)
	c.sendMu.Unlock()
	c.signalWriter()
	return true
}

// takeWriteBatch 按先进先出顺序提取一小批消息到工作协程本地，避免网络 I/O 期间持锁。
func (c *Client) takeWriteBatch(batch *[WS_WRITE_BATCH_SIZE]*outboundMessage) int {
	c.sendMu.Lock()
	defer c.sendMu.Unlock()
	if c.closed.Load() {
		c.discardPendingLocked()
		return 0
	}
	if c.terminalMessage != nil {
		batch[0] = c.terminalMessage
		c.terminalMessage = nil
		return 1
	}
	if c.closing.Load() {
		return 0
	}
	n := c.sendQueue.PopBatch(batch[:])
	for _, message := range batch[:n] {
		c.queuedBytes -= int64(len(message.payload))
	}
	return n
}

// discardPendingLocked 在连接清理时释放载荷及底层数组。
func (c *Client) discardPendingLocked() {
	c.terminalMessage = nil
	c.sendQueue.Release()
	c.queuedBytes = 0
}

func (c *Client) signalWriter() {
	select {
	case c.writeReady <- struct{}{}:
	default:
	}
}
