package di

import (
	"context"
	"testing"
	"time"

	"lark/apps/gateway/internal/config"
	"lark/apps/gateway/internal/ws"
	"lark/pkg/conf"

	"go.uber.org/fx"
)

func TestConsumerStartFailureRollsBackWebSocket(t *testing.T) {
	var server *ws.Server
	app := NewApp(&config.Config{WebSocket: conf.WsServer{IP: "127.0.0.1"}, WsToken: conf.WsToken{Key: "0123456789abcdef"}},
		fx.Populate(&server), fx.NopLogger)
	if err := app.Err(); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	// Consumer 配置无效，应在 WebSocket 已监听后启动失败并反向关闭监听器。
	if err := app.Start(ctx); err == nil {
		_ = app.Stop(ctx)
		t.Fatal("consumer with no topic unexpectedly started")
	}
	closed := make(chan struct{})
	go func() { server.Wait(); close(closed) }()
	select {
	case <-closed:
	case <-ctx.Done():
		t.Fatal("startup failure did not roll back websocket service")
	}
}
