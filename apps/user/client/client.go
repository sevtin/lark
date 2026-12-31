package client

import (
	"google.golang.org/grpc"

	pb "lark/pkg/proto/pb_user"
)

type UserClient interface{ pb.UserServiceClient }

func NewUserClient(conn *grpc.ClientConn) UserClient {
	return pb.NewUserServiceClient(conn)
}
