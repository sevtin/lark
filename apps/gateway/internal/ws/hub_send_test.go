package ws

import "testing"

func TestSendToUserRoutesToAllOnlinePlatforms(t *testing.T) {
	for _, platforms := range [][]int32{nil, {1, 3, 5}, {1, 2, 3, 4, 5}} {
		h := newTestHub()
		var recipients []*Client
		for _, platform := range platforms {
			client := newClient(h, nil, 42, platform)
			h.sessions.register(client)
			recipients = append(recipients, client)
		}
		otherUser := newClient(h, nil, 99, 1)
		otherPlatform := newClient(h, nil, 42, 6)
		h.sessions.register(otherUser)
		h.sessions.register(otherPlatform)

		payload := []byte("private message")
		online, queued := h.SendToUser(42, payload)
		if online != len(platforms) || queued != len(platforms) {
			t.Fatalf("platforms=%v: online=%d queued=%d", platforms, online, queued)
		}
		var shared *outboundMessage
		for _, client := range recipients {
			var batch [WS_WRITE_BATCH_SIZE]*outboundMessage
			if client.takeWriteBatch(&batch) != 1 {
				t.Fatalf("platform %d did not receive exactly one message", client.key.Platform)
			}
			if shared == nil {
				shared = batch[0]
			}
			if batch[0] != shared || &batch[0].payload[0] != &payload[0] {
				t.Fatal("platforms did not share the original immutable payload")
			}
			if !batch[0].prepareFrame || batch[0].preparedFrame != nil || batch[0].closeAfterWrite {
				t.Fatal("business message lost lazy shared frame preparation or became a close notification")
			}
		}
		if otherUser.sendQueue.Len() != 0 || otherPlatform.sendQueue.Len() != 0 {
			t.Fatal("message reached another user or a platform outside 1 through 5")
		}
		shutdownTestHub(t, h)
	}
}

func TestSendToUserSkipsUnavailableQueues(t *testing.T) {
	h := newTestHub()
	t.Cleanup(func() { shutdownTestHub(t, h) })
	h.settings.maxQueuedMessages = 2
	h.settings.maxQueuedBytes = 5
	clients := make([]*Client, 5)
	for i := range clients {
		clients[i] = newClient(h, nil, 42, int32(i+1))
		h.sessions.register(clients[i])
	}
	clients[0].Send([]byte("a"))
	clients[0].Send([]byte("b"))    // 消息数量已满。
	clients[2].Send([]byte("1234")) // 剩余字节不足。
	clients[3].Close()
	func() {
		clients[1].sendMu.Lock() // 队列锁竞争不应阻塞其他平台。
		defer clients[1].sendMu.Unlock()
		online, queued := h.SendToUser(42, []byte("go"))
		if online != 4 || queued != 1 {
			t.Fatalf("partial admission: online=%d queued=%d", online, queued)
		}
		clients[4].Send([]byte("123"))
		online, queued = h.SendToUser(42, []byte("go"))
		if online != 4 || queued != 0 {
			t.Fatalf("all queues unavailable: online=%d queued=%d", online, queued)
		}
	}()
	if clients[0].sendQueue.Len() != 2 || clients[1].sendQueue.Len() != 0 || clients[2].queuedBytes != 4 || clients[3].sendQueue.Len() != 0 {
		t.Fatal("rejected platforms retained new payloads or changed existing queue contents")
	}
	if got := queuedMessages(clients[4]); len(got) != 2 || string(got[0]) != "go" || string(got[1]) != "123" {
		t.Fatalf("healthy platform payloads=%q", got)
	}
}

func TestSendToUserIgnoresEmptyPayload(t *testing.T) {
	h := newTestHub()
	t.Cleanup(func() { shutdownTestHub(t, h) })
	client := newClient(h, nil, 42, 5)
	h.sessions.register(client)
	for _, payload := range [][]byte{nil, {}} {
		online, queued := h.SendToUser(42, payload)
		if online != 1 || queued != 0 || client.sendQueue.Len() != 0 {
			t.Fatalf("empty message: online=%d queued=%d", online, queued)
		}
	}
}
