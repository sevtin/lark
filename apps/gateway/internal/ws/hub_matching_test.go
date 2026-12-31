package ws

import (
	"context"
	"errors"
	"testing"
)

func TestSendToMatchingSharesOneMessage(t *testing.T) {
	h := newTestHub()
	t.Cleanup(func() { shutdownTestHub(t, h) })
	var clients []*Client
	for _, key := range []ClientKey{{10, 1}, {10, 5}, {20, 3}, {30, 1}, {10, 6}, {0, 1}, {-1, 1}} {
		client := newClient(h, nil, key.UserID, key.Platform)
		h.sessions.register(client)
		clients = append(clients, client)
	}
	payload := []byte("shared message")
	online, queued, err := h.SendToMatching(context.Background(), func(uid int64) bool { return uid == 10 || uid == 20 || uid <= 0 }, payload)
	if err != nil || online != 3 || queued != 3 {
		t.Fatalf("online=%d queued=%d error=%v", online, queued, err)
	}
	var shared *outboundMessage
	for i, client := range clients {
		var batch [WS_WRITE_BATCH_SIZE]*outboundMessage
		n := client.takeWriteBatch(&batch)
		if i >= 3 {
			if n != 0 {
				t.Fatal("message reached an invalid or unmatched connection")
			}
			continue
		}
		if n != 1 {
			t.Fatal("matching connection did not receive exactly one message")
		}
		if shared == nil {
			shared = batch[0]
		}
		if batch[0] != shared || &batch[0].payload[0] != &payload[0] || !batch[0].prepareFrame {
			t.Fatal("recipients did not share one immutable message and prepared frame")
		}
	}
}

func TestSendToMatchingCancellation(t *testing.T) {
	h := newTestHub()
	t.Cleanup(func() { shutdownTestHub(t, h) })
	h.sessions.register(newClient(h, nil, 10, 1))
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	online, queued, err := h.SendToMatching(ctx, func(int64) bool { t.Fatal("cancelled scan invoked matcher"); return true }, []byte("message"))
	if !errors.Is(err, context.Canceled) || online != 0 || queued != 0 {
		t.Fatalf("online=%d queued=%d error=%v", online, queued, err)
	}
}

func TestSendToUsersDeduplicatesAndSharesPayload(t *testing.T) {
	h := newTestHub()
	t.Cleanup(func() { shutdownTestHub(t, h) })
	var clients []*Client
	for _, key := range []ClientKey{{10, 1}, {10, 5}, {20, 3}, {30, 1}} {
		client := newClient(h, nil, key.UserID, key.Platform)
		h.sessions.register(client)
		clients = append(clients, client)
	}
	payload := []byte("targets")
	online, queued, err := h.SendToUsers(context.Background(), []int64{10, 10, 20, 0, -1, 999}, payload)
	if err != nil || online != 3 || queued != 3 {
		t.Fatalf("online=%d queued=%d error=%v", online, queued, err)
	}
	var shared *outboundMessage
	for i, client := range clients {
		var batch [WS_WRITE_BATCH_SIZE]*outboundMessage
		n := client.takeWriteBatch(&batch)
		if i == 3 {
			if n != 0 {
				t.Fatal("unlisted user received a message")
			}
			continue
		}
		if n != 1 {
			t.Fatal("target received a duplicate or missing message")
		}
		if shared == nil {
			shared = batch[0]
		}
		if batch[0] != shared || &batch[0].payload[0] != &payload[0] {
			t.Fatal("target users did not share one immutable payload")
		}
	}
}
