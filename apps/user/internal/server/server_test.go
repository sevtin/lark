package server

import (
	"context"
	"net"
	"strings"
	"testing"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
	"google.golang.org/grpc/test/bufconn"

	"lark/apps/user/internal/config"
	pb "lark/pkg/proto/pb_user"
)

type testUserService struct {
	pb.UnimplementedUserServiceServer
}

func (testUserService) SignIn(ctx context.Context, req *pb.SignInReq) (*pb.SignInResp, error) {
	if req.Password == "panic" {
		panic("private diagnostic")
	}
	return &pb.SignInResp{Msg: "success", Data: &pb.TokenData{Uid: 42}}, nil
}

func TestInternalCredentialsAndRecovery(t *testing.T) {
	secret := strings.Repeat("s", 32)
	listener := bufconn.Listen(1 << 20)
	server := NewServer(&config.Config{ServiceSecret: secret}, testUserService{})
	defer server.Stop()
	defer listener.Close()
	go func() { _ = server.Serve(listener) }()

	conn, err := grpc.NewClient("passthrough:///user-test",
		grpc.WithTransportCredentials(insecure.NewCredentials()),
		grpc.WithContextDialer(func(context.Context, string) (net.Conn, error) { return listener.Dial() }),
	)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	client := pb.NewUserServiceClient(conn)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	for _, credentials := range []string{"", "wrong"} {
		callCtx := metadata.AppendToOutgoingContext(ctx, "x-service-secret", credentials)
		if _, err := client.SignIn(callCtx, &pb.SignInReq{}); status.Code(err) != codes.Unauthenticated {
			t.Fatalf("invalid internal credentials accepted: %v", err)
		}
	}
	authenticated := metadata.AppendToOutgoingContext(ctx, "x-service-secret", secret)
	resp, err := client.SignIn(authenticated, &pb.SignInReq{})
	if err != nil || resp.GetData().GetUid() != 42 {
		t.Fatalf("authenticated request failed: %v, %v", resp, err)
	}
	_, err = client.SignIn(authenticated, &pb.SignInReq{Password: "panic"})
	if status.Code(err) != codes.Internal || strings.Contains(err.Error(), "private diagnostic") {
		t.Fatalf("panic was not safely recovered: %v", err)
	}
	// Recovery must leave the server able to handle subsequent requests.
	if _, err := client.SignIn(authenticated, &pb.SignInReq{}); err != nil {
		t.Fatalf("server stopped after handler panic: %v", err)
	}
}
