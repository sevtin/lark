package xgin

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os/signal"
	"strconv"
	"syscall"
	"time"

	"github.com/gin-gonic/gin"
)

type GinServer struct{ Engine *gin.Engine }

func NewGinServer() *GinServer {
	engine := gin.New()
	engine.Use(gin.Recovery())
	return &GinServer{Engine: engine}
}

func (s *GinServer) Use(middleware ...gin.HandlerFunc) gin.IRoutes {
	return s.Engine.Use(middleware...)
}

// Run keeps signal handling at the legacy application entry point.
func (s *GinServer) Run(port int) {
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	done := make(chan error, 1)
	go func() { done <- s.RunContext(ctx, port) }()
	var err error
	select {
	case err = <-done:
	case <-ctx.Done():
		stop()
		err = <-done
	}
	if err != nil {
		panic(fmt.Errorf("http server failed: %w", err))
	}
}

func (s *GinServer) RunContext(ctx context.Context, port int) error {
	listener, err := net.Listen("tcp", ":"+strconv.Itoa(port))
	if err != nil {
		return err
	}
	return s.Serve(ctx, listener)
}

// Serve takes ownership of listener and returns after serving and shutdown finish.
func (s *GinServer) Serve(ctx context.Context, listener net.Listener) error {
	server := &http.Server{Handler: s.Engine, ReadHeaderTimeout: 5 * time.Second, IdleTimeout: 60 * time.Second}
	defer server.Close()
	done := make(chan error, 1)
	go func() {
		err := server.Serve(listener)
		if err == http.ErrServerClosed {
			err = nil
		}
		done <- err
	}()
	select {
	case err := <-done:
		return err
	case <-ctx.Done():
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		err := server.Shutdown(shutdownCtx)
		return errors.Join(err, <-done)
	}
}
