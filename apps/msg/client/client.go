package client

import (
	"google.golang.org/grpc"

	pb "lark/pkg/proto/pb_msg"
)

type MsgClient interface{ pb.MsgServiceClient }

func NewMsgClient(conn *grpc.ClientConn) MsgClient { return pb.NewMsgServiceClient(conn) }
