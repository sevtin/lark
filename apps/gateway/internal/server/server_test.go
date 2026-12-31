package server

import (
	"context"
	"net"
	"testing"
	"time"

	"lark/apps/gateway/internal/config"
	"lark/apps/gateway/internal/ws"
	"lark/pkg/conf"

	"go.uber.org/fx"
)

type recordedLifecycle struct{ hook fx.Hook }

func (l *recordedLifecycle) Append(hook fx.Hook) { l.hook = hook }

func TestWebSocketLifecycleReportsBindFailure(t *testing.T) {
	occupied, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer occupied.Close()
	cfg := &config.Config{WebSocket: conf.WsServer{IP: "127.0.0.1", Port: occupied.Addr().(*net.TCPAddr).Port}}
	server := ws.NewServerWithoutAuth(&cfg.WebSocket, nil)
	lifecycle := new(recordedLifecycle)
	RegisterLifecycle(lifecycle, cfg, server, nil)
	if err := lifecycle.hook.OnStart(context.Background()); err == nil {
		t.Fatal("startup succeeded with an occupied websocket port")
	}
	if err := server.Shutdown(context.Background()); err != nil {
		t.Fatal(err)
	}
}

func TestWebSocketLifecycleStartsAndStops(t *testing.T) {
	cfg := &config.Config{WebSocket: conf.WsServer{IP: "127.0.0.1"}}
	server := ws.NewServerWithoutAuth(&cfg.WebSocket, nil)
	lifecycle := new(recordedLifecycle)
	RegisterLifecycle(lifecycle, cfg, server, nil)
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	if err := lifecycle.hook.OnStart(ctx); err != nil {
		t.Fatal(err)
	}
	if err := lifecycle.hook.OnStop(ctx); err != nil {
		t.Fatal(err)
	}
	server.Wait()
}
