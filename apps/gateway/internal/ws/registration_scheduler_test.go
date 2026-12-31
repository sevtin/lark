package ws

import (
	"bufio"
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"lark/pkg/conf"

	"github.com/gorilla/websocket"
)

type blockedHijackWriter struct {
	http.ResponseWriter
	entered chan struct{}
	release chan struct{}
}

func (w *blockedHijackWriter) Hijack() (net.Conn, *bufio.ReadWriter, error) {
	c, r, e := w.ResponseWriter.(http.Hijacker).Hijack()
	if e == nil {
		close(w.entered)
		<-w.release
	}
	return c, r, e
}
func TestShutdownWaitsForHijackedUpgrade(t *testing.T) {
	ws := NewServerWithoutAuth(&conf.WsServer{MaxConnections: 16}, nil)
	ws.hub.Run()
	entered, release, handled := make(chan struct{}), make(chan struct{}), make(chan struct{})
	handler := ws.httpServer.Handler
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer close(handled)
		handler.ServeHTTP(&blockedHijackWriter{w, entered, release}, r)
	}))
	ws.httpServer = server.Config
	defer server.Close()
	defer func() {
		select {
		case <-release:
		default:
			close(release)
		}
		<-handled
		shutdownTestHub(t, ws.hub)
	}()
	dialed := make(chan struct{})
	go func() {
		defer close(dialed)
		c, _, _ := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(server.URL, "http")+"/ws?uid=1&platform=1", nil)
		if c != nil {
			c.Close()
		}
	}()
	select {
	case <-entered:
	case <-time.After(time.Second):
		t.Fatal("not hijacked")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Millisecond)
	defer cancel()
	if err := ws.Shutdown(ctx); err != context.DeadlineExceeded {
		t.Fatalf("Shutdown during blocked upgrade = %v", err)
	}
	select {
	case <-ws.done:
		t.Fatal("Wait completed before upgrade cleanup")
	default:
	}
	// 释放已劫持的处理器，并确认所有预留名额均已释放。
	close(release)
	<-handled
	<-dialed
	ctx2, cancel2 := context.WithTimeout(context.Background(), time.Second)
	defer cancel2()
	if err := ws.Shutdown(ctx2); err != nil {
		t.Fatal(err)
	}
	ws.Wait()
	if got := ws.hub.connectionCount.Load(); got != 0 {
		t.Fatalf("connections after shutdown = %d", got)
	}
}
