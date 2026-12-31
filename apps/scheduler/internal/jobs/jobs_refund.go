package jobs

import (
	"context"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"golang.org/x/sync/semaphore"
	"gorm.io/gorm"
	redclient "lark/apps/red/client"
	"lark/apps/scheduler/internal/scheduler"
	walletclient "lark/apps/wallet/client"
	"lark/domain/repo"
	"lark/pkg/common/xmysql"
	"lark/pkg/constant"
	dto "lark/pkg/proto/dto_wallet"
)

const (
	refundCompensationCronExpr = "0 */5 * * * *"
	refundScanBatchSize        = 100
	refundRPCConcurrency       = 4
	refundRPCTimeout           = 5 * time.Second
	refundJobBudget            = 2 * time.Minute
)

type candidateReader interface {
	Candidates(ctx context.Context, returning bool, through uint64, afterTime uint64, afterID uint64, limit int) ([]*dto.ReturnCandidate, error)
}
type scanCursor struct{ through, afterTime, afterID uint64 }
type refundJob struct {
	name       string
	reader     candidateReader
	process    func(context.Context, uint64) (uint32, error)
	now        func(context.Context) (uint64, error)
	quota      *semaphore.Weighted
	cursors    [2]scanCursor
	firstQueue int
	budget     time.Duration
	rpcTimeout time.Duration
	batchSize  int
}
type RefundJobs struct{ Jobs []scheduler.Job }

// NewRefundJobs只创建一份进程级配额；scheduler约定仅部署单实例。
func NewRefundJobs(db *gorm.DB, transfers repo.WalletTransferRepository, envelopes repo.RedEnvelopeRepository, wallets walletclient.MaintenanceClient, reds redclient.MaintenanceClient) *RefundJobs {
	quota := semaphore.NewWeighted(refundRPCConcurrency)
	clock := func(ctx context.Context) (uint64, error) { return xmysql.NowMillis(ctx, db) }
	return &RefundJobs{Jobs: []scheduler.Job{
		newWalletReturnJob(transfers, wallets, clock, quota),
		newRedReturnJob(envelopes, reds, clock, quota),
	}}
}

func newRefundJob(name string, reader candidateReader, process func(context.Context, uint64) (uint32, error), now func(context.Context) (uint64, error), quota *semaphore.Weighted) *refundJob {
	return &refundJob{
		name:       name,
		reader:     reader,
		process:    process,
		now:        now,
		quota:      quota,
		budget:     refundJobBudget,
		rpcTimeout: refundRPCTimeout,
		batchSize:  refundScanBatchSize,
	}
}

func (j *refundJob) Name() string { return j.name }
func (j *refundJob) Spec() string { return refundCompensationCronExpr }

func (j *refundJob) Run(parent context.Context, _ []string) error {
	// 每个队列拥有独立预算，交替先后顺序，避免某类积压占满整次执行。
	first := j.firstQueue
	j.firstQueue = 1 - first
	var failures int
	for n := 0; n < 2; n++ {
		queue := (first + n) % 2
		ctx, cancel := context.WithTimeout(parent, j.budget/2)
		err := j.scanQueue(ctx, queue)
		cancel()
		if err != nil {
			failures++
			slog.Error("refund queue incomplete", "job", j.name, "returning", queue == 1, "error", err)
		}
		if parent.Err() != nil {
			return parent.Err()
		}
	}
	if failures > 0 {
		return fmt.Errorf("%s: %d refund queues incomplete; inspect structured logs", j.name, failures)
	}
	return nil
}

func (j *refundJob) scanQueue(ctx context.Context, queue int) error {
	cursor := &j.cursors[queue]
	if cursor.through == 0 {
		now, err := j.now(ctx)
		if err != nil {
			return err
		}
		cursor.through = now
	}
	failed := 0
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		rows, err := j.reader.Candidates(ctx, queue == 1, cursor.through, cursor.afterTime, cursor.afterID, j.batchSize)
		if err != nil {
			return err
		}
		attempted, failures := j.processBatch(ctx, rows)
		failed += failures
		prefix := 0
		for prefix < len(rows) && attempted[prefix] {
			cursor.afterTime, cursor.afterID = rows[prefix].DueTs, rows[prefix].BizId
			prefix++
		}
		if prefix < len(rows) {
			return fmt.Errorf("budget/cancellation left unattempted candidates; %d RPC failures", failed)
		}
		if len(rows) < j.batchSize {
			*cursor = scanCursor{}
			break
		}
	}
	if failed > 0 {
		return fmt.Errorf("%d independent refund RPC failures; original IDs retained for retry", failed)
	}
	return nil
}

func (j *refundJob) processBatch(ctx context.Context, rows []*dto.ReturnCandidate) ([]bool, int) {
	attempted := make([]bool, len(rows))
	failed := 0
	var outcomes [constant.ReturnContended + 1]int
	var mu sync.Mutex
	var workers sync.WaitGroup
	indices := make(chan int)
	for range refundRPCConcurrency {
		workers.Add(1)
		go func() {
			defer workers.Done()
			for index := range indices {
				if err := j.quota.Acquire(ctx, 1); err != nil {
					return
				}
				if ctx.Err() != nil {
					j.quota.Release(1)
					return
				}
				attempted[index] = true
				callCtx, cancel := context.WithTimeout(ctx, j.rpcTimeout)
				outcome, err := j.process(callCtx, rows[index].BizId)
				cancel()
				j.quota.Release(1)
				if err == nil && (outcome < constant.ReturnCompleted || outcome > constant.ReturnContended) {
					err = fmt.Errorf("unknown refund outcome %d", outcome)
				}
				mu.Lock()
				if err != nil {
					failed++
				} else {
					outcomes[outcome]++
				}
				mu.Unlock()
				slog.Info("refund candidate attempted", "job", j.name, "biz_id", rows[index].BizId, "outcome", outcome, "error", err)
			}
		}()
	}
dispatch:
	for i := range rows {
		select {
		case indices <- i:
		case <-ctx.Done():
			break dispatch
		}
	}
	close(indices)
	workers.Wait()
	total := 0
	for _, value := range attempted {
		if value {
			total++
		}
	}
	slog.Info("refund batch finished", "job", j.name, "scanned", len(rows), "attempted", total, "completed", outcomes[constant.ReturnCompleted], "settled", outcomes[constant.ReturnSettled], "not_due", outcomes[constant.ReturnNotDue], "contended", outcomes[constant.ReturnContended], "failed", failed, "unstarted", len(rows)-total)
	return attempted, failed
}
