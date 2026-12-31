package xrpc

import (
	"context"
	"crypto/subtle"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
)

// ServiceAuth protects internal RPCs. Use TLS or a private network as well;
// service credentials identify the gateway, access tokens identify the user.
func ServiceAuth(secret string) grpc.UnaryServerInterceptor {
	return func(ctx context.Context, req any, info *grpc.UnaryServerInfo, handler grpc.UnaryHandler) (any, error) {
		values := metadata.ValueFromIncomingContext(ctx, "x-service-secret")
		if len(secret) < 32 || len(values) != 1 || subtle.ConstantTimeCompare([]byte(values[0]), []byte(secret)) != 1 {
			return nil, status.Error(codes.Unauthenticated, "invalid service credentials")
		}
		if _, ok := ctx.Deadline(); !ok {
			var cancel context.CancelFunc
			ctx, cancel = context.WithTimeout(ctx, 10*time.Second)
			defer cancel()
		}
		return handler(ctx, req)
	}
}

// ClientAuth adds internal credentials and a bounded deadline to every
// RPC, preserving request cancellation. Business parameters are carried in Req.

func ClientAuth(secret string, timeout time.Duration) grpc.UnaryClientInterceptor {
	return func(ctx context.Context, method string, req, reply any, conn *grpc.ClientConn, invoke grpc.UnaryInvoker, opts ...grpc.CallOption) error {
		ctx, cancel := context.WithTimeout(ctx, timeout)
		defer cancel()
		ctx = metadata.AppendToOutgoingContext(ctx, "x-service-secret", secret)
		return invoke(ctx, method, req, reply, conn, opts...)
	}
}
