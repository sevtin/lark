package server

import (
	"go.uber.org/fx"
	"google.golang.org/grpc"

	"lark/apps/friend/internal/config"
	"lark/apps/friend/internal/service"
	registry_etcd "lark/pkg/common/xrpc/registry/etcd"
	"lark/pkg/common/xserver"
	pb "lark/pkg/proto/pb_friend"
)

func NewServer(cfg *config.Config, business service.FriendService) *grpc.Server {
	server := xserver.NewGRPC(cfg.ServiceSecret)
	pb.RegisterFriendServiceServer(server, business)
	return server
}
func RegisterLifecycle(lifecycle fx.Lifecycle, cfg *config.Config, server *grpc.Server, discovery *registry_etcd.Registry, shutdown fx.Shutdowner) {
	xserver.RegisterGRPCLifecycle(lifecycle, xserver.GRPCConfig{Name: cfg.Name, InstanceID: cfg.InstanceID, IP: cfg.IP, Port: cfg.Port}, server, discovery, shutdown)
}
