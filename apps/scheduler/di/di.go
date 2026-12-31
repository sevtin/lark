package di

import (
	"context"
	"log"
	"os"
	"time"

	"go.uber.org/fx"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
	redclient "lark/apps/red/client"
	walletclient "lark/apps/wallet/client"

	"lark/apps/scheduler/internal/config"
	"lark/apps/scheduler/internal/jobs"
	"lark/apps/scheduler/internal/scheduler"
	"lark/domain/repo"
	"lark/pkg/common/xdi"
	"lark/pkg/common/xrpc"
)

const lifecycleTimeout = 15 * time.Second

func NewApp(cfg config.Config, options ...fx.Option) *fx.App {
	return fx.New(append(appOptions(cfg), options...)...)
}

func appOptions(cfg config.Config) []fx.Option {
	return []fx.Option{
		fx.StartTimeout(lifecycleTimeout),
		fx.StopTimeout(lifecycleTimeout),
		xdi.Mysql(cfg.Mysql),
		xdi.Registry(cfg.Etcd, cfg.Namespace),
		xdi.RPCClient(cfg.GRPC.Wallet.ServiceName, walletclient.NewMaintenanceClient, grpc.WithTransportCredentials(insecure.NewCredentials()), grpc.WithUnaryInterceptor(xrpc.ClientAuth(cfg.ServiceSecret, cfg.GRPC.Wallet.Timeout))),
		xdi.RPCClient(cfg.GRPC.Red.ServiceName, redclient.NewMaintenanceClient, grpc.WithTransportCredentials(insecure.NewCredentials()), grpc.WithUnaryInterceptor(xrpc.ClientAuth(cfg.ServiceSecret, cfg.GRPC.Red.Timeout))),
		fx.Provide(
			repo.NewJobRecordRepository,
			repo.NewWalletTransferRepository,
			repo.NewRedEnvelopeRepository,
			jobs.NewRefundJobs,
			func(records repo.JobRecordRepository, refunds *jobs.RefundJobs) (*scheduler.Scheduler, error) {
				logger := log.New(os.Stderr, "scheduler: ", log.LstdFlags)
				return scheduler.New(
					refunds.Jobs,
					scheduler.NewRunner(records, time.Now),
					func(err error) { logger.Print(err) },
				)
			},
		),
		fx.Invoke(registerLifecycle),
	}
}

func registerLifecycle(lifecycle fx.Lifecycle, service *scheduler.Scheduler) {
	lifecycle.Append(fx.Hook{
		OnStart: func(context.Context) error {
			// 启动钩子的上下文只覆盖启动阶段，任务由 Stop 统一取消。
			return service.Start(context.Background())
		},
		OnStop: service.Stop,
	})
}
