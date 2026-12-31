// Package testutil supplies an in-memory gRPC harness for the real message query service.
package testutil

import (
	"context"
	"net"
	"testing"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/test/bufconn"

	"lark/apps/history/client"
	"lark/apps/history/internal/service"
	"lark/pkg/common/xrpc"
	"lark/pkg/common/xserver"
	pb "lark/pkg/proto/pb_history"
)

type MessageQueryDependencies = service.MessageQueryDependencies

func NewMessageQueryClient(t testing.TB, dependencies MessageQueryDependencies) client.MessageQueryClient {
	t.Helper()
	listener := bufconn.Listen(4 << 20)
	server := xserver.NewGRPC("message-query-test-secret-32-bytes-long")
	pb.RegisterMessageQueryServiceServer(server, service.NewMessageQueryService(dependencies))
	go func() { _ = server.Serve(listener) }()
	connection, err := grpc.NewClient("passthrough:///message-query-test",
		grpc.WithContextDialer(func(ctx context.Context, _ string) (net.Conn, error) { return listener.DialContext(ctx) }),
		grpc.WithTransportCredentials(insecure.NewCredentials()),
		grpc.WithUnaryInterceptor(xrpc.ClientAuth("message-query-test-secret-32-bytes-long", 10*time.Second)),
	)
	if err != nil {
		server.Stop()
		listener.Close()
		t.Fatal(err)
	}
	t.Cleanup(func() { connection.Close(); server.Stop(); listener.Close() })
	return client.NewMessageQueryClient(connection)
}
