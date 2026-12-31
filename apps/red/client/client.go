package client

import (
	"google.golang.org/grpc"
	pb "lark/pkg/proto/pb_red"
)

type RedClient interface{ pb.RedServiceClient }

func NewRedClient(conn *grpc.ClientConn) RedClient { return pb.NewRedServiceClient(conn) }

type MaintenanceClient interface{ pb.RedMaintenanceServiceClient }

func NewMaintenanceClient(conn *grpc.ClientConn) MaintenanceClient {
	return pb.NewRedMaintenanceServiceClient(conn)
}
