package di

import (
	"go.uber.org/fx"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"

	conversation_client "lark/apps/conversation/client"
	friend_client "lark/apps/friend/client"
	group_client "lark/apps/group/client"
	history_client "lark/apps/history/client"
	"lark/apps/interfaces/internal/config"
	"lark/apps/interfaces/internal/ctrl/ctrl_conversation"
	"lark/apps/interfaces/internal/ctrl/ctrl_friend"
	"lark/apps/interfaces/internal/ctrl/ctrl_group"
	"lark/apps/interfaces/internal/ctrl/ctrl_history"
	"lark/apps/interfaces/internal/ctrl/ctrl_msg"
	"lark/apps/interfaces/internal/ctrl/ctrl_oss"
	"lark/apps/interfaces/internal/ctrl/ctrl_red"
	"lark/apps/interfaces/internal/ctrl/ctrl_user"
	"lark/apps/interfaces/internal/ctrl/ctrl_wallet"
	"lark/apps/interfaces/internal/router"
	"lark/apps/interfaces/internal/server"
	msg_client "lark/apps/msg/client"
	oss_client "lark/apps/oss/client"
	red_client "lark/apps/red/client"
	user_client "lark/apps/user/client"
	wallet_client "lark/apps/wallet/client"
	"lark/pkg/common/xdi"
	"lark/pkg/common/xrpc"
)

// 历史接口最多100条，每条合并快照最多512KiB；64MiB为正文及协议元数据留出容量。
const historyRPCMaxResponseBytes = 64 * 1024 * 1024

func NewApp(cfg *config.Config, options ...fx.Option) *fx.App {
	base := []fx.Option{
		fx.Supply(cfg),
		xdi.Redis(cfg.Redis),
		xdi.Registry(cfg.Etcd, cfg.Namespace),
		xdi.Tokens(cfg.Token),
		xdi.RPCClient(cfg.GRPC.User.ServiceName, user_client.NewUserClient,
			grpc.WithTransportCredentials(insecure.NewCredentials()),
			grpc.WithUnaryInterceptor(xrpc.ClientAuth(cfg.ServiceSecret, cfg.GRPC.User.Timeout)),
		),
		xdi.RPCClient(cfg.GRPC.Msg.ServiceName, msg_client.NewMsgClient,
			grpc.WithTransportCredentials(insecure.NewCredentials()),
			grpc.WithUnaryInterceptor(xrpc.ClientAuth(cfg.ServiceSecret, cfg.GRPC.Msg.Timeout)),
		),
		xdi.RPCClient(cfg.GRPC.Friend.ServiceName, friend_client.NewFriendClient,
			grpc.WithTransportCredentials(insecure.NewCredentials()),
			grpc.WithUnaryInterceptor(xrpc.ClientAuth(cfg.ServiceSecret, cfg.GRPC.Friend.Timeout))),
		xdi.RPCClient(cfg.GRPC.Group.ServiceName, group_client.NewGroupClient,
			grpc.WithTransportCredentials(insecure.NewCredentials()),
			grpc.WithUnaryInterceptor(xrpc.ClientAuth(cfg.ServiceSecret, cfg.GRPC.Group.Timeout))),
		xdi.RPCClient(cfg.GRPC.History.ServiceName, history_client.NewHistoryClient,
			grpc.WithDefaultCallOptions(grpc.MaxCallRecvMsgSize(historyRPCMaxResponseBytes)),
			grpc.WithTransportCredentials(insecure.NewCredentials()),
			grpc.WithUnaryInterceptor(xrpc.ClientAuth(cfg.ServiceSecret, cfg.GRPC.History.Timeout))),
		xdi.RPCClient(cfg.GRPC.Conversation.ServiceName, conversation_client.NewConversationClient,
			grpc.WithTransportCredentials(insecure.NewCredentials()),
			grpc.WithUnaryInterceptor(xrpc.ClientAuth(cfg.ServiceSecret, cfg.GRPC.Conversation.Timeout))),
		xdi.RPCClient(cfg.GRPC.OSS.ServiceName, oss_client.NewOSSClient,
			grpc.WithTransportCredentials(insecure.NewCredentials()),
			grpc.WithUnaryInterceptor(xrpc.ClientAuth(cfg.ServiceSecret, cfg.GRPC.OSS.Timeout))),
		xdi.RPCClient(cfg.GRPC.Wallet.ServiceName, wallet_client.NewWalletClient, grpc.WithTransportCredentials(insecure.NewCredentials()), grpc.WithUnaryInterceptor(xrpc.ClientAuth(cfg.ServiceSecret, cfg.GRPC.Wallet.Timeout))),
		xdi.RPCClient(cfg.GRPC.Red.ServiceName, red_client.NewRedClient, grpc.WithTransportCredentials(insecure.NewCredentials()), grpc.WithUnaryInterceptor(xrpc.ClientAuth(cfg.ServiceSecret, cfg.GRPC.Red.Timeout))),
		fx.Provide(
			ctrl_wallet.NewWalletCtrl,
			ctrl_red.NewRedCtrl,
			ctrl_oss.NewOSSCtrl,
			ctrl_conversation.NewConversationCtrl,
			ctrl_history.NewHistoryCtrl,
			ctrl_group.NewGroupCtrl,
			ctrl_friend.NewFriendCtrl,
			ctrl_msg.NewMsgCtrl,
			ctrl_user.NewUserCtrl,
			server.NewServer,
		),
		router.Module,
		fx.Invoke(server.RegisterLifecycle),
	}
	return fx.New(append(base, options...)...)
}
