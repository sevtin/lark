package jobs

import (
	"context"
	"fmt"

	"golang.org/x/sync/semaphore"
	redclient "lark/apps/red/client"
	"lark/domain/repo"
	red "lark/pkg/proto/pb_red"
)

// newRedReturnJob 创建红包过期及退回补偿任务，配额由任务集合共享。
func newRedReturnJob(envelopes repo.RedEnvelopeRepository, reds redclient.MaintenanceClient, now func(context.Context) (uint64, error), quota *semaphore.Weighted) *refundJob {
	return newRefundJob("red_return_compensation", envelopes, func(ctx context.Context, id uint64) (uint32, error) {
		resp, err := reds.ProcessEnvelopeReturn(ctx, &red.ProcessEnvelopeReturnReq{EnvelopeId: id})
		if err != nil {
			return 0, err
		}
		if resp == nil || resp.Code != 0 || resp.Data == nil {
			return 0, fmt.Errorf("red return response unavailable")
		}
		return resp.Data.Outcome, nil
	}, now, quota)
}
