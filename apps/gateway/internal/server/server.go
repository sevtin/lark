package server

import (
	"context"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"strconv"

	"go.uber.org/fx"

	"lark/apps/gateway/internal/config"
	"lark/apps/gateway/internal/ws"
	"lark/pkg/common/xjwt"
)

func NewServer(cfg *config.Config, tokens *xjwt.WsTokenManager) *ws.Server {
	return ws.NewServer(&cfg.WebSocket, nil, tokens)
}

func RegisterLifecycle(lifecycle fx.Lifecycle, cfg *config.Config, server *ws.Server, shutdown fx.Shutdowner) {
	var served chan struct{}
	lifecycle.Append(fx.Hook{
		OnStart: func(ctx context.Context) error {
			listener, err := (&net.ListenConfig{}).Listen(ctx, "tcp", net.JoinHostPort(cfg.WebSocket.IP, strconv.Itoa(cfg.WebSocket.Port)))
			if err != nil {
				return err
			}
			served = make(chan struct{})
			go func() {
				defer close(served)
				if err := server.Serve(listener); err != nil && !errors.Is(err, http.ErrServerClosed) {
					slog.Error("gateway websocket server stopped", "error", err)
					_ = shutdown.Shutdown(fx.ExitCode(1))
				}
			}()
			return nil
		},
		OnStop: func(ctx context.Context) error {
			err := server.Shutdown(ctx)
			if served == nil {
				return err
			}
			select {
			case <-served:
				return err
			case <-ctx.Done():
				return errors.Join(err, ctx.Err())
			}
		},
	})
}
