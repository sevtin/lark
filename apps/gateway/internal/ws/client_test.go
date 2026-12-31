package ws

import (
	"sync"
	"testing"
)

func TestCloseConnIsIdempotentAndReleasesConnectionOnce(t *testing.T) {
	h := newTestHub()
	h.connectionCount.Store(1)
	client := newClient(h, nil, 1, 1)
	client.connectionReserved = true
	var group sync.WaitGroup
	for i := 0; i < 32; i++ {
		group.Add(1)
		go func() {
			defer group.Done()
			client.closeConnection()
		}()
	}
	group.Wait()
	if got := h.connectionCount.Load(); got != 0 {
		t.Fatalf("connections = %d, want 0", got)
	}
	if got := len(h.unregisterQueue); got != 1 {
		t.Fatalf("unregister events = %d, want 1", got)
	}
}

func TestClientSendTransfersPayloadWithoutCopy(t *testing.T) {
	client := newClient(newTestHub(), nil, 1, 1)
	message := []byte("original")
	if !client.Send(message) {
		t.Fatal("message was not queued")
	}

	client.sendMu.Lock()
	queued := client.sendQueue.buffer[client.sendQueue.head]
	client.sendMu.Unlock()
	if &queued.payload[0] != &message[0] {
		t.Fatal("Send copied the transferred payload")
	}
	if queued.preparedFrame != nil {
		t.Fatal("single-recipient message unnecessarily prepared a shared frame")
	}
}

func TestConcurrentClientSendPreservesQueueBudgets(t *testing.T) {
	h := newTestHub()
	h.settings.maxQueuedMessages = 64
	client := newClient(h, nil, 1, 1)
	// messages 是并发写入测试提交的消息数量。
	const messages = 32
	var sends sync.WaitGroup
	for i := 0; i < messages; i++ {
		sends.Add(1)
		go func() {
			defer sends.Done()
			client.Send([]byte{byte(i)})
		}()
	}
	sends.Wait()
	client.sendMu.Lock()
	queued := client.sendQueue.Len()
	client.sendMu.Unlock()
	if queued == 0 || queued > messages || client.queuedBytes != int64(queued) {
		t.Fatalf("invalid queue budget: messages=%d bytes=%d", queued, client.queuedBytes)
	}
	seen := make(map[byte]bool)
	for _, message := range queuedMessages(client) {
		if len(message) != 1 || int(message[0]) >= messages || seen[message[0]] {
			t.Fatalf("duplicate or malformed concurrent payload: %v", message)
		}
		seen[message[0]] = true
	}
}

func TestBusinessClosePayloadIsNotControlMessage(t *testing.T) {
	client := newClient(newTestHub(), nil, 1, 1)
	if !client.Send([]byte(METHOD_CLOSE)) {
		t.Fatal("business message was not queued")
	}
	client.sendMu.Lock()
	queued := client.sendQueue.buffer[client.sendQueue.head]
	client.sendMu.Unlock()
	if queued.closeAfterWrite {
		t.Fatal("business payload CLOSE was treated as an internal close command")
	}
	if !closeMessage.closeAfterWrite {
		t.Fatal("internal close message lost its close marker")
	}
}

func TestClientGetUID(t *testing.T) {
	client := newClient(newTestHub(), nil, 99, 1)
	if got := client.UID(); got != 99 {
		t.Fatalf("UID() = %d, want 99", got)
	}
}

func TestPendingByteLimitAndBatchAccounting(t *testing.T) {
	h := newTestHub()
	h.settings.maxQueuedBytes = 5
	c := newClient(h, nil, 1, 1)
	c.Send([]byte("abc"))
	var batch [WS_WRITE_BATCH_SIZE]*outboundMessage
	if n := c.takeWriteBatch(&batch); n != 1 || c.queuedBytes != 0 {
		t.Fatalf("batch=%d bytes=%d", n, c.queuedBytes)
	}
	c.Send([]byte("12345"))
	if c.queuedBytes != 5 {
		t.Fatalf("bytes=%d", c.queuedBytes)
	}
	c.Send([]byte("x"))
	if !c.isOnline() || c.queuedBytes != 5 || c.sendQueue.Len() != 1 {
		t.Fatal("byte overflow must drop the new message and keep client online")
	}
	c.closeConnection()
	h.sessions.unregister(c)
	if c.sendQueue.buffer != nil || c.queuedBytes != 0 {
		t.Fatal("disconnect retained pending payloads")
	}
}

func TestOversizedSendRejectedBeforeQueueing(t *testing.T) {
	h := newTestHub()
	h.settings.maxQueuedBytes = 2
	c := newClient(h, nil, 1, 1)
	c.Send([]byte("large"))
	if !c.isOnline() || c.sendQueue.Len() != 0 || c.queuedBytes != 0 {
		t.Fatal("oversized payload was not dropped without disconnecting")
	}
}
