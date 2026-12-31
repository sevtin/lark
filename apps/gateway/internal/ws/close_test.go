package ws

import (
	"bytes"
	"net"
	"testing"
	"time"
)

func TestTerminalNotificationBypassesFullQueue(t *testing.T) {
	for _, terminal := range []struct {
		name    string
		message *outboundMessage
	}{
		{name: "close", message: closeMessage},
		{name: "kick", message: kickMessage},
	} {
		t.Run(terminal.name, func(t *testing.T) {
			h, client, peer := pendingKickClient(t, time.Second)
			h.settings.maxQueuedMessages = 1
			h.settings.maxQueuedBytes = 1
			client.Send([]byte("x"))
			client.closeWithMessage(terminal.message)
			client.closeWithMessage(terminal.message) // 重复关闭不得覆盖或丢弃终止通知。
			if client.isOnline() {
				t.Fatal("close left session online")
			}
			client.startWriter()
			_ = peer.SetReadDeadline(time.Now().Add(time.Second))
			_, payload, err := peer.ReadMessage()
			if err != nil || !bytes.Equal(payload, terminal.message.payload) {
				t.Fatalf("close notification=%q err=%v", payload, err)
			}
			if _, _, err := peer.ReadMessage(); err == nil {
				t.Fatal("socket survived close notification")
			} else if e, ok := err.(net.Error); ok && e.Timeout() {
				t.Fatal("socket was not closed after notification")
			}
			shutdownTestHub(t, h)
			if h.connectionCount.Load() != 0 {
				t.Fatal("close retained connection quota")
			}
		})
	}
}

func TestCloseDeadlineWithoutAvailableWriter(t *testing.T) {
	h, client, peer := pendingKickClient(t, 40*time.Millisecond)
	client.Close()
	_ = peer.SetReadDeadline(time.Now().Add(time.Second))
	if _, _, err := peer.ReadMessage(); err == nil {
		t.Fatal("socket survived close deadline")
	} else if e, ok := err.(net.Error); ok && e.Timeout() {
		t.Fatal("close deadline failed to release socket")
	}
	shutdownTestHub(t, h)
	if h.connectionCount.Load() != 0 {
		t.Fatal("close deadline retained connection quota")
	}
}
