package client

import (
	"google.golang.org/grpc"

	pb "lark/pkg/proto/pb_group"
)

type GroupClient interface{ pb.GroupServiceClient }

func NewGroupClient(conn *grpc.ClientConn) GroupClient {
	return pb.NewGroupServiceClient(conn)
}
