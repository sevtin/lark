package server

import (
	"go.uber.org/fx"
	"google.golang.org/grpc"

	"lark/apps/oss/internal/config"
	"lark/apps/oss/internal/service"
	registry_etcd "lark/pkg/common/xrpc/registry/etcd"
	"lark/pkg/common/xserver"
	"lark/pkg/proto/pb_oss"
)

func NewServer(cfg *config.Config, business *service.OSSService) *grpc.Server {
	server := xserver.NewGRPC(cfg.ServiceSecret, grpc.MaxRecvMsgSize(pb_oss.MaxRPCBytes))
	pb_oss.RegisterOSSServiceServer(server, business)
	return server
}
func RegisterLifecycle(lifecycle fx.Lifecycle, cfg *config.Config, server *grpc.Server, discovery *registry_etcd.Registry, shutdown fx.Shutdowner) {
	xserver.RegisterGRPCLifecycle(lifecycle, xserver.GRPCConfig{Name: cfg.Name, InstanceID: cfg.InstanceID, IP: cfg.IP, Port: cfg.Port}, server, discovery, shutdown)
}
