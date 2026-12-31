package server

import (
	"go.uber.org/fx"
	"google.golang.org/grpc"
	"lark/apps/red/internal/config"
	"lark/apps/red/internal/service"
	registry_etcd "lark/pkg/common/xrpc/registry/etcd"
	"lark/pkg/common/xserver"
	pb "lark/pkg/proto/pb_red"
)

func NewServer(cfg *config.Config, business service.RedService) *grpc.Server {
	server := xserver.NewGRPC(cfg.ServiceSecret)
	pb.RegisterRedServiceServer(server, business)
	pb.RegisterRedMaintenanceServiceServer(server, business)
	return server
}
func RegisterLifecycle(lifecycle fx.Lifecycle, cfg *config.Config, server *grpc.Server, discovery *registry_etcd.Registry, shutdown fx.Shutdowner) {
	xserver.RegisterGRPCLifecycle(lifecycle, xserver.GRPCConfig{Name: cfg.Name, InstanceID: cfg.InstanceID, IP: cfg.IP, Port: cfg.Port}, server, discovery, shutdown)
}
