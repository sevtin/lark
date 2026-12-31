package server

import (
	"context"
	"errors"
	"net"
	"net/http"
	"strconv"
	"time"

	"go.uber.org/fx"

	"lark/apps/oss/internal/config"
	"lark/apps/oss/internal/storage"
	"lark/pkg/common/xgin"
	"lark/pkg/middleware"
)

func NewHTTPServer(local *storage.Local) *xgin.GinServer {
	server := xgin.NewGinServer()
	_ = server.Engine.SetTrustedProxies(nil)
	server.Use(middleware.Cors())
	server.Engine.GET("/healthz", health)
	server.Engine.GET("/files/:resource_id", getFile(local))
	server.Engine.HEAD("/files/:resource_id", headFile(local))
	return server
}
func RegisterHTTPLifecycle(lifecycle fx.Lifecycle, cfg *config.Config, server *xgin.GinServer, shutdown fx.Shutdowner) {
	httpServer := &http.Server{Handler: server.Engine, ReadHeaderTimeout: 5 * time.Second, IdleTimeout: 60 * time.Second}
	lifecycle.Append(fx.Hook{
		OnStart: func(ctx context.Context) error {
			listener, err := net.Listen("tcp", net.JoinHostPort(cfg.HTTPIP, strconv.Itoa(cfg.HTTPPort)))
			if err != nil {
				return err
			}
			go func() {
				if err := httpServer.Serve(listener); err != nil && !errors.Is(err, http.ErrServerClosed) {
					_ = shutdown.Shutdown(fx.ExitCode(1))
				}
			}()
			return nil
		},
		OnStop: func(ctx context.Context) error {
			if err := httpServer.Shutdown(ctx); err != nil {
				return errors.Join(err, httpServer.Close())
			}
			return nil
		},
	})
}
