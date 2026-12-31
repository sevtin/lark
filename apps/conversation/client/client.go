package client

import (
	"google.golang.org/grpc"

	pb "lark/pkg/proto/pb_conversation"
)

type ConversationClient interface{ pb.ConversationServiceClient }

func NewConversationClient(conn *grpc.ClientConn) ConversationClient {
	return pb.NewConversationServiceClient(conn)
}
