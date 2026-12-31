package ws

import (
	"context"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"lark/pkg/conf"

	"github.com/gorilla/websocket"
)

func shutdownTestHub(t *testing.T, h *Hub) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if err := h.Shutdown(ctx); err != nil {
		t.Fatal(err)
	}
}

// 仅在 Shutdown 完成后检查资源，避免与受管工作协程并发读取。
func assertHubReleased(t *testing.T, h *Hub) {
	t.Helper()
	if h.connectionCount.Load() != 0 || h.OnlineConnections() != 0 || len(h.registerQueue) != 0 || len(h.unregisterQueue) != 0 {
		t.Fatal("shutdown retained connections or queued lifecycle work")
	}
	h.liveConnections.Range(func(_, _ any) bool { t.Error("shutdown retained a physical connection"); return false })
	for _, queue := range h.dispatcher.queues {
		if len(queue) != 0 {
			t.Fatal("shutdown retained inbound messages")
		}
	}
}

func TestCleanupIndependentOfBlockedCallback(t *testing.T) {
	n := 1
	entered := make(chan struct{}, n)
	release := make(chan struct{})
	h := NewHub(&conf.WsServer{MaxConnections: n + 10}, func(*Message) { entered <- struct{}{}; <-release })
	defer func() { close(release); shutdownTestHub(t, h) }()
	h.Run()
	for i := 0; i < n; i++ {
		client := newClient(h, nil, int64(i+1), 1)
		h.sessions.register(client)
		h.dispatcher.enqueueInbound(&Message{Client: client, Stream: &Stream{Method: "CUSTOM"}})
	}
	for i := 0; i < n; i++ {
		select {
		case <-entered:
		case <-time.After(2 * time.Second):
			t.Fatal("callback did not start")
		}
	}
	victim := newClient(h, nil, 10000, 1)
	victim.Send([]byte("pending"))
	victim.closeConnection()
	deadline := time.Now().Add(time.Second)
	for time.Now().Before(deadline) {
		victim.sendMu.Lock()
		released := victim.closed.Load() && victim.sendQueue.buffer == nil
		victim.sendMu.Unlock()
		if released {
			return
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatal("blocked callback prevented socket and payload cleanup")
}

func TestHeartbeatEffectivePeriodFitsTimeout(t *testing.T) {
	for _, config := range []conf.WsServer{
		{PingPeriod: 100, PongWait: 500, WriteWait: 10},
		{PingPeriod: 1001, PongWait: 1500, WriteWait: 3000},
		{PongWait: 1},
	} {
		h := NewHub(&config, nil)
		period := time.Duration(len(h.heartbeat.buckets)) * h.heartbeat.tickInterval
		if period > h.settings.pingInterval || period+h.settings.writeTimeout >= h.settings.pongTimeout {
			t.Fatalf("unsafe heartbeat: period=%v write=%v timeout=%v", period, h.settings.writeTimeout, h.settings.pongTimeout)
		}
	}
}

func TestShutdownClosesWebSocketAndWorkers(t *testing.T) {
	ws := NewServerWithoutAuth(&conf.WsServer{MaxConnections: 16}, nil)
	ws.hub.Run()
	server := httptest.NewServer(ws.httpServer.Handler)
	defer server.Close()
	peer, _, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(server.URL, "http")+"/ws?uid=1&platform=1", nil)
	if err != nil {
		t.Fatal(err)
	}
	defer peer.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if err := ws.Shutdown(ctx); err != nil {
		t.Fatal(err)
	}
	ws.Wait()
	_ = peer.SetReadDeadline(time.Now().Add(time.Second))
	if _, _, err := peer.ReadMessage(); err == nil {
		t.Fatal("WebSocket survived shutdown")
	}
	assertHubReleased(t, ws.hub)
	if ws.hub.reserveConnection() {
		t.Fatal("shutdown still admits connections")
	}
	if err := ws.Shutdown(ctx); err != nil {
		t.Fatal(err)
	}
}

func TestShutdownDeadlineWhileCallbackBlocked(t *testing.T) {
	entered, release := make(chan struct{}), make(chan struct{})
	h := NewHub(&conf.WsServer{MaxConnections: 16}, func(*Message) { close(entered); <-release })
	defer func() { close(release); shutdownTestHub(t, h) }()
	h.Run()
	client := newClient(h, nil, 1, 1)
	h.sessions.register(client)
	h.dispatcher.enqueueInbound(&Message{Client: client, Stream: &Stream{Method: "CUSTOM"}})
	<-entered
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	if err := h.Shutdown(ctx); err != context.DeadlineExceeded {
		t.Fatalf("got %v", err)
	}
	if h.OnlineConnections() != 0 {
		t.Fatal("blocked callback prevented socket cleanup")
	}
}

func TestConcurrentStartAndShutdown(t *testing.T) {
	for i := 0; i < 10; i++ {
		h := NewHub(&conf.WsServer{MaxConnections: 16}, nil)
		started := make(chan struct{})
		go func() { h.Run(); close(started) }()
		shutdownTestHub(t, h)
		<-started
	}
}

func TestConcurrentTaskAdmissionAndShutdown(t *testing.T) {
	for range 10 {
		h := newTestHub()
		var accepted, completed atomic.Int64
		var producers sync.WaitGroup
		var firstAdmission sync.Once
		start := make(chan struct{})
		admitted := make(chan struct{})
		for range 16 {
			producers.Add(1)
			go func() {
				defer producers.Done()
				<-start
				for range 100 {
					if h.startTask(func() { completed.Add(1) }) {
						accepted.Add(1)
						firstAdmission.Do(func() { close(admitted) })
					}
				}
			}()
		}
		close(start)
		<-admitted
		h.beginShutdown()
		producers.Wait()
		shutdownTestHub(t, h)
		if accepted.Load() != completed.Load() {
			t.Fatalf("shutdown missed tasks: accepted=%d completed=%d", accepted.Load(), completed.Load())
		}
		if h.startTask(func() { t.Error("task ran after shutdown") }) {
			t.Fatal("shutdown still admits tasks")
		}
	}
}

func TestSubsecondHeartbeatKeepsConnectionAlive(t *testing.T) {
	ws := NewServerWithoutAuth(&conf.WsServer{MaxConnections: 16, PingPeriod: 100, PongWait: 500, WriteWait: 10}, nil)
	ws.hub.Run()
	defer shutdownTestHub(t, ws.hub)
	server := httptest.NewServer(ws.httpServer.Handler)
	defer server.Close()
	peer, _, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(server.URL, "http")+"/ws?uid=1&platform=1", nil)
	if err != nil {
		t.Fatal(err)
	}
	defer peer.Close()
	start := time.Now()
	for time.Since(start) < 700*time.Millisecond {
		_ = peer.SetReadDeadline(time.Now().Add(time.Second))
		_, payload, err := peer.ReadMessage()
		if err != nil {
			t.Fatal(err)
		}
		if string(payload) != METHOD_PING {
			t.Fatalf("heartbeat = %q", payload)
		}
		if err := peer.WriteMessage(websocket.TextMessage, WS_MSG_BUF_PONG); err != nil {
			t.Fatal(err)
		}
	}
}
