package xserver

import (
	"context"
	"errors"
	"net"
	"strconv"
	"testing"
	"time"

	"go.uber.org/fx"

	"lark/pkg/common/xrpc/registry"
)

type rejectingRegistry struct{}

func (rejectingRegistry) Register(context.Context, *registry.ServiceInstance) error {
	return errors.New("registration failed")
}
func (rejectingRegistry) Deregister(context.Context, *registry.ServiceInstance) error { return nil }
func TestRegistrationFailureReleasesListener(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := listener.Addr().(*net.TCPAddr).Port
	listener.Close()
	server := NewGRPC("test-internal-service-secret-0123456789")
	app := fx.New(fx.NopLogger, fx.Invoke(func(lifecycle fx.Lifecycle, shutdown fx.Shutdowner) {
		RegisterGRPCLifecycle(lifecycle, GRPCConfig{Name: "test", InstanceID: "test-1", IP: "127.0.0.1", Port: port}, server, rejectingRegistry{}, shutdown)
	}))
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	if err := app.Start(ctx); err == nil {
		t.Fatal("lost registry failure")
	}
	reopened, err := net.Listen("tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(port)))
	if err != nil {
		t.Fatalf("failed startup leaked listener: %v", err)
	}
	reopened.Close()
}
