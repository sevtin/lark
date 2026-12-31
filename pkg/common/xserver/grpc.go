package xserver

import (
	"context"
	"errors"
	"net"
	"strconv"

	"go.uber.org/fx"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"lark/pkg/common/xlog"
	"lark/pkg/common/xrpc"
	"lark/pkg/common/xrpc/registry"
)

// GRPCConfig describes the service instance owned by the current Fx app.
type GRPCConfig struct {
	Name       string
	InstanceID string
	IP         string
	Port       int
}

// NewGRPC installs internal authentication and panic recovery for native gRPC.
func NewGRPC(secret string, options ...grpc.ServerOption) *grpc.Server {
	base := []grpc.ServerOption{grpc.MaxRecvMsgSize(1 << 20)}
	base = append(base, options...)
	base = append(base, grpc.ChainUnaryInterceptor(xrpc.ServiceAuth(secret), recoverRequest))
	return grpc.NewServer(base...)
}
func recoverRequest(ctx context.Context, req any, info *grpc.UnaryServerInfo, handler grpc.UnaryHandler) (resp any, err error) {
	defer func() {
		if recovered := recover(); recovered != nil {
			xlog.Errorf("RPC %s panicked", info.FullMethod)
			err = status.Error(codes.Internal, "service unavailable")
		}
	}()
	return handler(ctx, req)
}

func RegisterGRPCLifecycle(lifecycle fx.Lifecycle, cfg GRPCConfig, server *grpc.Server, discovery registry.Registrar, shutdown fx.Shutdowner) {
	instance := &registry.ServiceInstance{
		ID:        cfg.InstanceID,
		Name:      cfg.Name,
		Version:   "v1",
		Endpoints: []string{"grpc://" + net.JoinHostPort(cfg.IP, strconv.Itoa(cfg.Port))},
	}
	lifecycle.Append(fx.Hook{
		OnStart: func(ctx context.Context) error {
			listener, err := net.Listen("tcp", net.JoinHostPort(cfg.IP, strconv.Itoa(cfg.Port)))
			if err != nil {
				return err
			}
			go func() {
				if err := server.Serve(listener); err != nil && !errors.Is(err, grpc.ErrServerStopped) {
					_ = shutdown.Shutdown(fx.ExitCode(1))
				}
			}()
			if err := discovery.Register(ctx, instance); err != nil {
				server.Stop()
				_ = listener.Close()
				return err
			}
			return nil
		},
		OnStop: func(ctx context.Context) error {
			err := discovery.Deregister(ctx, instance)
			stopped := make(chan struct{})
			go func() {
				server.GracefulStop()
				close(stopped)
			}()
			select {
			case <-stopped:
				return err
			case <-ctx.Done():
				server.Stop()
				<-stopped
				return errors.Join(err, ctx.Err())
			}
		},
	})
}
