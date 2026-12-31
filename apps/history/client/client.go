package client

import (
	"google.golang.org/grpc"

	pb "lark/pkg/proto/pb_history"
)

type HistoryClient interface{ pb.HistoryServiceClient }

func NewHistoryClient(conn *grpc.ClientConn) HistoryClient { return pb.NewHistoryServiceClient(conn) }

// MessageQueryClient is the internal message read-model client; it performs no business orchestration.
type MessageQueryClient interface{ pb.MessageQueryServiceClient }

func NewMessageQueryClient(conn *grpc.ClientConn) MessageQueryClient {
	return pb.NewMessageQueryServiceClient(conn)
}
