package server

import (
	"context"
	"errors"
	"net"
	"net/http"
	"strconv"
	"time"

	"go.uber.org/fx"

	"lark/apps/interfaces/internal/config"
	"lark/pkg/common/xgin"
	"lark/pkg/middleware"
)

func NewServer(cfg *config.Config) (*xgin.GinServer, error) {
	server := xgin.NewGinServer()
	if err := server.Engine.SetTrustedProxies(cfg.TrustedProxies); err != nil {
		return nil, err
	}
	server.Use(middleware.Cors(cfg.AllowedOrigins...))
	server.Engine.GET("/healthz", health)
	return server, nil
}

func RegisterLifecycle(lifecycle fx.Lifecycle, cfg *config.Config, server *xgin.GinServer, shutdown fx.Shutdowner) {
	var listener net.Listener
	httpServer := &http.Server{
		Handler:           server.Engine,
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       15 * time.Second,
		WriteTimeout:      15 * time.Second,
		IdleTimeout:       60 * time.Second,
		MaxHeaderBytes:    16 << 10,
	}
	lifecycle.Append(fx.Hook{
		OnStart: func(ctx context.Context) error {
			var err error
			listener, err = net.Listen("tcp", net.JoinHostPort(cfg.IP, strconv.Itoa(cfg.Port)))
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
