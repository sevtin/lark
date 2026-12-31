package client

import (
	"google.golang.org/grpc"
	pb "lark/pkg/proto/pb_wallet"
)

type WalletClient interface{ pb.WalletServiceClient }

func NewWalletClient(conn *grpc.ClientConn) WalletClient { return pb.NewWalletServiceClient(conn) }

type MaintenanceClient interface {
	pb.WalletMaintenanceServiceClient
}

func NewMaintenanceClient(conn *grpc.ClientConn) MaintenanceClient {
	return pb.NewWalletMaintenanceServiceClient(conn)
}
