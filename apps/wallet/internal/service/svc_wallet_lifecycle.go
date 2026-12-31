package service

import (
	"context"

	"go.uber.org/fx"

	"lark/apps/internal/funding"
	"lark/domain/cache"
	"lark/pkg/constant"
	pb "lark/pkg/proto/pb_wallet"
)

func RegisterLifecycle(lifecycle fx.Lifecycle, business WalletService, dispatcher *funding.Dispatcher, expiry cache.FundingExpiry) {
	funding.RegisterWorkers(lifecycle, dispatcher, expiry, cache.FundingTransfer, []uint32{constant.WalletEventRecharge, constant.WalletEventWithdrawal, constant.WalletEventTransferPay, constant.WalletEventTransferReceive, constant.WalletEventTransferReturn}, func(ctx context.Context, id uint64) error {
		_, err := business.ProcessTransferReturn(ctx, &pb.ProcessTransferReturnReq{TransferId: id})
		return err
	}, nil)
}
