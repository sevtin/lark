package ws

import (
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"lark/pkg/conf"
	"lark/pkg/xhttp"

	"github.com/gorilla/websocket"
)

func TestReplacementSendsKickAndClosesOldSession(t *testing.T) {
	ws := NewServerWithoutAuth(&conf.WsServer{MaxConnections: 16}, nil)
	ws.hub.startLifecycleWorkers()
	defer shutdownTestHub(t, ws.hub)
	server := httptest.NewServer(ws.httpServer.Handler)
	defer server.Close()
	url := "ws" + strings.TrimPrefix(server.URL, "http") + "/ws?uid=1&platform=1"
	old, _, err := websocket.DefaultDialer.Dial(url, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer old.Close()
	var victim *Client
	deadline := time.Now().Add(time.Second)
	for time.Now().Before(deadline) {
		if c, ok := ws.hub.sessions.load(newClientKey(1, 1)); ok {
			victim = c
			break
		}
		time.Sleep(time.Millisecond)
	}
	if victim == nil {
		t.Fatal("old session was not registered")
	}
	next, _, err := websocket.DefaultDialer.Dial(url, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer next.Close()
	deadline = time.Now().Add(time.Second)
	for !victim.closing.Load() && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	if victim.isOnline() {
		t.Fatal("kicked session remains online")
	}
	victim.kick() // 重复踢出不得覆盖原有的终止通知。
	if victim.Send([]byte("late data")) {
		t.Fatal("kicked session accepted a business message")
	}
	_ = old.SetReadDeadline(time.Now().Add(time.Second))
	kind, payload, err := old.ReadMessage()
	if err != nil {
		t.Fatal(err)
	}
	var notification struct {
		Method string           `json:"method"`
		Data   KickNotification `json:"data"`
	}
	if err := json.Unmarshal(payload, &notification); err != nil {
		t.Fatalf("first message is not a kick notification: %s: %v", payload, err)
	}
	if kind != websocket.TextMessage || notification.Method != METHOD_KICK || notification.Data.Code != xhttp.ERROR_CODE_HTTP_ACCOUNT_KICKED_OUT || notification.Data.Message != xhttp.ERROR_HTTP_ACCOUNT_KICKED_OUT {
		t.Fatalf("unexpected notification: %s", payload)
	}
	if _, _, err := old.ReadMessage(); err == nil {
		t.Fatal("kicked connection remains open")
	}
	_ = next.SetReadDeadline(time.Now().Add(time.Second))
	if err := next.WriteMessage(websocket.TextMessage, []byte(METHOD_PING)); err != nil {
		t.Fatal(err)
	}
	_, payload, err = next.ReadMessage()
	if err != nil || string(payload) != METHOD_PONG {
		t.Fatalf("replacement session is not usable: %q, %v", payload, err)
	}
}

// pendingKickClient 保留已升级连接的跟踪记录，但不启动写入协程，以模拟写队列无限等待，无需制造网络拥塞。
func pendingKickClient(t *testing.T, timeout time.Duration) (*Hub, *Client, *websocket.Conn) {
	t.Helper()
	h := NewHub(&conf.WsServer{MaxConnections: 16}, nil)
	h.settings.writeTimeout = timeout
	accepted := make(chan *Client, 1)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := h.upgrader.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		if !h.reserveConnection() {
			_ = conn.Close()
			return
		}
		client := newClient(h, conn, 1, 1)
		client.connectionReserved = true
		h.liveConnections.Store(client, struct{}{})
		accepted <- client
	}))
	peer, _, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(server.URL, "http"), nil)
	if err != nil {
		server.Close()
		t.Fatal(err)
	}
	t.Cleanup(func() { peer.Close(); server.Close(); shutdownTestHub(t, h) })
	select {
	case client := <-accepted:
		return h, client, peer
	case <-time.After(time.Second):
		t.Fatal("upgrade did not finish")
		return nil, nil, nil
	}
}

func TestKickDeadlineIncludesWriterScheduling(t *testing.T) {
	h, client, peer := pendingKickClient(t, 40*time.Millisecond)
	client.kick()
	client.sendMu.Lock()
	timer := client.closeTimer
	client.sendMu.Unlock()
	for i := 0; i < 10; i++ {
		client.kick()
	}
	client.sendMu.Lock()
	unchanged := timer == client.closeTimer
	client.sendMu.Unlock()
	if !unchanged {
		t.Fatal("repeated kick extended deadline")
	}
	// 写入通知已就绪，但该测试刻意没有启动连接 writer。
	if len(client.writeReady) != 1 {
		t.Fatal("expected queued kick")
	}
	_ = peer.SetReadDeadline(time.Now().Add(time.Second))
	if _, _, err := peer.ReadMessage(); err == nil {
		t.Fatal("kick did not close socket")
	} else if e, ok := err.(net.Error); ok && e.Timeout() {
		t.Fatal("kick deadline failed to close socket")
	}
	// Shutdown 还需等待可能仍在清理的定时器回调。
	shutdownTestHub(t, h)
	if !client.closed.Load() || h.connectionCount.Load() != 0 {
		t.Fatal("deadline did not release connection quota")
	}
	client.sendMu.Lock()
	defer client.sendMu.Unlock()
	if client.closeTimer != nil {
		t.Fatal("expired timer was retained")
	}
}

func TestKickDeadlineCanceledOnEarlyCloseAndShutdown(t *testing.T) {
	for _, shutdown := range []bool{false, true} {
		name := "early close"
		if shutdown {
			name = "shutdown"
		}
		t.Run(name, func(t *testing.T) {
			h, client, _ := pendingKickClient(t, time.Hour)
			client.kick()
			if !shutdown {
				client.closeConnection()
			}
			// 若未取消定时器的任务计数，Shutdown 将阻塞一小时。
			shutdownTestHub(t, h)
			client.sendMu.Lock()
			defer client.sendMu.Unlock()
			if client.closeTimer != nil || h.connectionCount.Load() != 0 {
				t.Fatal("close retained timer or connection")
			}
		})
	}
}

func TestKickDeadlineRacesWithConnectionClose(t *testing.T) {
	for i := 0; i < 10; i++ {
		h, client, _ := pendingKickClient(t, 2*time.Millisecond)
		client.kick()
		closed := make(chan struct{})
		go func() {
			defer close(closed)
			time.Sleep(2 * time.Millisecond)
			client.closeConnection()
		}()
		<-closed
		shutdownTestHub(t, h)
		if h.connectionCount.Load() != 0 {
			t.Fatal("concurrent close leaked connection quota")
		}
	}
}
