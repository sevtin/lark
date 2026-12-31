package funding

import (
	"context"
	"go.uber.org/fx"
	"lark/domain/cache"
	"log/slog"
	"sync"
	"time"
)

const expiryWorkerCount = 4
const cacheMaintenanceInterval = 2 * time.Second

// RegisterWorkers只装配后台生命周期；资金规则仍由传入的所属业务方法执行。
func RegisterWorkers(lifecycle fx.Lifecycle, dispatcher *Dispatcher, expiry cache.FundingExpiry, kind string, eventTypes []uint32, process func(context.Context, uint64) error, maintain func(context.Context) error) {
	var cancel context.CancelFunc
	var done chan struct{}
	lifecycle.Append(fx.Hook{
		OnStart: func(context.Context) error {
			ctx, stop := context.WithCancel(context.Background())
			ids, faults, err := expiry.Watch(ctx, kind)
			if err != nil {
				stop()
				return err
			}
			cancel = stop
			done = make(chan struct{})
			var group sync.WaitGroup
			group.Add(1)
			go func() { defer group.Done(); dispatcher.Run(ctx, eventTypes) }()
			for i := 0; i < expiryWorkerCount; i++ {
				group.Add(1)
				go func() {
					defer group.Done()
					for {
						select {
						case <-ctx.Done():
							return
						case id, ok := <-ids:
							if !ok {
								return
							}
							if err := process(ctx, id); err != nil && ctx.Err() == nil {
								slog.Error("funding expiry processing deferred to scan", "kind", kind, "biz_id", id, "error", err)
							}
						}
					}
				}()
			}
			group.Add(1)
			go func() {
				defer group.Done()
				for {
					select {
					case <-ctx.Done():
						return
					case err, ok := <-faults:
						if !ok {
							return
						}
						slog.Error("funding expiry subscription", "kind", kind, "error", err)
					}
				}
			}()
			if maintain != nil {
				group.Add(1)
				go func() {
					defer group.Done()
					ticker := time.NewTicker(cacheMaintenanceInterval)
					defer ticker.Stop()
					for {
						select {
						case <-ctx.Done():
							return
						case <-ticker.C:
							if err := maintain(ctx); err != nil && ctx.Err() == nil {
								slog.Error("funding cache maintenance", "kind", kind, "error", err)
							}
						}
					}
				}()
			}
			go func() { group.Wait(); close(done) }()
			return nil
		},
		OnStop: func(ctx context.Context) error {
			if cancel == nil {
				return nil
			}
			cancel()
			select {
			case <-done:
				return nil
			case <-ctx.Done():
				return ctx.Err()
			}
		},
	})
}
