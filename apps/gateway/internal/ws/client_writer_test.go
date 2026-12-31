package ws

import (
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gorilla/websocket"
)

// stalledWriteConn 在握手完成后模拟持续阻塞的网络写入，Close 可立即解除阻塞。
type stalledWriteConn struct {
	net.Conn
	stalled   atomic.Bool
	entered   chan struct{}
	closed    chan struct{}
	writeOnce sync.Once
	closeOnce sync.Once
}

func (c *stalledWriteConn) Write(p []byte) (int, error) {
	if c.stalled.Load() {
		c.writeOnce.Do(func() { close(c.entered) })
		<-c.closed
		return 0, net.ErrClosed
	}
	return c.Conn.Write(p)
}

func (c *stalledWriteConn) Close() error {
	err := c.Conn.Close()
	c.closeOnce.Do(func() { close(c.closed) })
	return err
}

type stalledWriteListener struct {
	net.Listener
	accepted chan *stalledWriteConn
}

func (l *stalledWriteListener) Accept() (net.Conn, error) {
	conn, err := l.Listener.Accept()
	if err != nil {
		return nil, err
	}
	wrapped := &stalledWriteConn{Conn: conn, entered: make(chan struct{}), closed: make(chan struct{})}
	l.accepted <- wrapped
	return wrapped, nil
}

func TestBlockedWriterIsolationAndCleanup(t *testing.T) {
	for _, action := range []string{"shutdown", "close", "kick"} {
		t.Run(action, func(t *testing.T) {
			h := newTestHub()
			h.settings.writeTimeout = time.Second
			t.Cleanup(func() { shutdownTestHub(t, h) })
			clients := make(chan *Client, 2)
			server := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				conn, err := h.upgrader.Upgrade(w, r, nil)
				if err != nil {
					return
				}
				client := newClient(h, conn, 1, 1)
				h.liveConnections.Store(client, struct{}{})
				client.startWriter()
				clients <- client
			}))
			listener := &stalledWriteListener{Listener: server.Listener, accepted: make(chan *stalledWriteConn, 2)}
			server.Listener = listener
			server.Start()
			defer server.Close()

			dial := func() (*Client, *websocket.Conn, *stalledWriteConn) {
				t.Helper()
				peer, _, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(server.URL, "http"), nil)
				if err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() { _ = peer.Close() })
				return <-clients, peer, <-listener.accepted
			}
			slow, _, transport := dial()
			healthy, peer, _ := dial()
			transport.stalled.Store(true)
			slow.Send([]byte("blocked"))
			select {
			case <-transport.entered:
			case <-time.After(2 * time.Second):
				t.Fatal("slow writer did not enter network write")
			}
			// 让健康连接经历多次忙闲切换，验证隔离效果和后续唤醒。
			for range 3 {
				healthy.Send([]byte("healthy"))
				_ = peer.SetReadDeadline(time.Now().Add(time.Second))
				_, payload, err := peer.ReadMessage()
				if err != nil || string(payload) != "healthy" {
					t.Fatalf("blocked writer delayed healthy client: payload=%q error=%v", payload, err)
				}
			}
			switch action {
			case "shutdown":
				shutdownTestHub(t, h)
			case "close":
				slow.Close()
			case "kick":
				slow.kick()
			}
			select {
			case <-transport.closed:
			case <-time.After(3 * time.Second):
				t.Fatal("cleanup did not interrupt blocked network write")
			}
			shutdownTestHub(t, h)
			if slow.sendQueue.Len() != 0 || healthy.sendQueue.Len() != 0 {
				t.Fatal("shutdown retained pending payloads")
			}
		})
	}
}
