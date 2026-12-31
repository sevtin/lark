package ws

import (
	"context"
	"net"
	"sync"
	"testing"
	"time"

	"lark/pkg/conf"
)

func TestServerBindFailureStopsAllWorkers(t *testing.T) {
	occupied, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer occupied.Close()
	server := NewServerWithoutAuth(&conf.WsServer{MaxConnections: 2}, nil)
	server.httpServer.Addr = occupied.Addr().String()
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		if err := server.Shutdown(ctx); err != nil {
			t.Error(err)
		}
	})
	var starts sync.WaitGroup
	for range 8 {
		starts.Add(1)
		go func() { defer starts.Done(); server.Run() }()
	}
	starts.Wait()
	select {
	case <-server.done:
	case <-time.After(2 * time.Second):
		t.Fatal("bind failure did not shut down server")
	}
	server.Wait()
	if server.hub.reserveConnection() || server.hub.connectionCount.Load() != 0 {
		t.Fatal("failed server still accepts connections")
	}
}

func TestRunAfterShutdownDoesNotReopenAdmission(t *testing.T) {
	server := NewServerWithoutAuth(&conf.WsServer{MaxConnections: 2}, nil)
	if err := server.Shutdown(context.Background()); err != nil {
		t.Fatal(err)
	}
	// net/http 的 Shutdown 状态应使 ListenAndServe 立即返回 ErrServerClosed。
	server.Run()
	server.serveHTTP()
	watchDone := make(chan struct{})
	go func() { defer close(watchDone); server.watchSignals() }()
	select {
	case <-watchDone:
	case <-time.After(time.Second):
		t.Fatal("signal watcher survived server shutdown")
	}
	if server.hub.startTask(func() { t.Error("late task ran") }) {
		t.Fatal("Run reopened a stopped hub")
	}
}

func TestStoppedHubRejectsClientTasks(t *testing.T) {
	for _, start := range []struct {
		name string
		run  func(*Client)
	}{
		{"reader", (*Client).startReader},
		{"writer", (*Client).startWriter},
		{"upgrade", func(c *Client) { c.hub.admitUpgradedClient(c) }},
	} {
		t.Run(start.name, func(t *testing.T) {
			h := newTestHub()
			shutdownTestHub(t, h)
			client := newClient(h, nil, 1, 1)
			start.run(client)
			if !client.closed.Load() || h.OnlineConnections() != 0 {
				t.Fatal("rejected client retained resources")
			}
		})
	}
}

func TestFullRegistrationQueueClosesUpgradedClient(t *testing.T) {
	h, client, peer := pendingKickClient(t, time.Second)
	h.registerQueue = make(chan *Client, 1)
	h.registerQueue <- newClient(h, nil, 2, 1)
	h.admitUpgradedClient(client)
	if !client.closed.Load() || h.connectionCount.Load() != 0 {
		t.Fatal("rejected registration leaked an upgraded connection")
	}
	_ = peer.SetReadDeadline(time.Now().Add(time.Second))
	if _, _, err := peer.ReadMessage(); err == nil {
		t.Fatal("rejected registration left socket open")
	}
}

func TestTerminalCloseDuringAdmissionStop(t *testing.T) {
	h, client, _ := pendingKickClient(t, time.Second)
	// 覆盖接纳已关闭、异步连接扫描尚未开始的窗口。
	h.lifecycleMu.Lock()
	h.stopping.Store(true)
	h.lifecycleMu.Unlock()
	client.Close()
	if !client.closed.Load() || h.connectionCount.Load() != 0 {
		t.Fatal("terminal close retained socket after task admission stopped")
	}
	client.sendMu.Lock()
	defer client.sendMu.Unlock()
	if client.closeTimer != nil || client.terminalMessage != nil {
		t.Fatal("rejected terminal close retained a timer or message")
	}
}
