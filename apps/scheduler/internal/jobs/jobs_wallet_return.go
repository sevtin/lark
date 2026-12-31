package jobs

import (
	"context"
	"fmt"

	"golang.org/x/sync/semaphore"
	walletclient "lark/apps/wallet/client"
	"lark/domain/repo"
	wallet "lark/pkg/proto/pb_wallet"
)

// newWalletReturnJob 创建转账过期及退回补偿任务，配额由任务集合共享。
func newWalletReturnJob(transfers repo.WalletTransferRepository, wallets walletclient.MaintenanceClient, now func(context.Context) (uint64, error), quota *semaphore.Weighted) *refundJob {
	return newRefundJob("wallet_return_compensation", transfers, func(ctx context.Context, id uint64) (uint32, error) {
		resp, err := wallets.ProcessTransferReturn(ctx, &wallet.ProcessTransferReturnReq{TransferId: id})
		if err != nil {
			return 0, err
		}
		if resp == nil || resp.Code != 0 || resp.Data == nil {
			return 0, fmt.Errorf("wallet return response unavailable")
		}
		return resp.Data.Outcome, nil
	}, now, quota)
}
