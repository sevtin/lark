package client

import (
	"google.golang.org/grpc"

	pb "lark/pkg/proto/pb_friend"
)

type FriendClient interface{ pb.FriendServiceClient }

func NewFriendClient(conn *grpc.ClientConn) FriendClient {
	return pb.NewFriendServiceClient(conn)
}
