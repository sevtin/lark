package service

import (
	"context"

	"go.uber.org/fx"

	"lark/apps/internal/funding"
	"lark/domain/cache"
	"lark/pkg/constant"
	pb "lark/pkg/proto/pb_red"
)

func RegisterLifecycle(lifecycle fx.Lifecycle, business RedService, dispatcher *funding.Dispatcher, expiry cache.FundingExpiry) {
	funding.RegisterWorkers(lifecycle, dispatcher, expiry, cache.FundingEnvelope, []uint32{constant.WalletEventEnvelopePay, constant.WalletEventEnvelopeClaim, constant.WalletEventEnvelopeReturn}, func(ctx context.Context, id uint64) error {
		_, err := business.ProcessEnvelopeReturn(ctx, &pb.ProcessEnvelopeReturnReq{EnvelopeId: id})
		return err
	}, business.MaintainCache)
}
