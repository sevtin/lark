package cache

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/go-redsync/redsync/v4"
	"github.com/redis/go-redis/v9"
	"lark/pkg/common/xredis"
)

const (
	FundingTransfer         = "transfer"
	FundingEnvelope         = "envelope"
	fundingLockLease        = 10 * time.Second
	fundingLockRenew        = 3 * time.Second
	fundingTopologyRefresh  = 30 * time.Second
	fundingSubscribeTimeout = 5 * time.Second
	fundingExpiryBuffer     = 128
)

var ErrFundingLockBusy = errors.New("funding business lock is already held")

type FundingExpiry interface {
	Acquire(ctx context.Context, kind string, id uint64) (context.Context, func(), error)
	SetDeadline(ctx context.Context, kind string, id uint64, expires uint64) error
	Watch(ctx context.Context, kind string) (<-chan uint64, <-chan error, error)
}
type fundingExpiry struct{ redis *xredis.Client }

func NewFundingExpiry(redis *xredis.Client) FundingExpiry { return &fundingExpiry{redis: redis} }

func (c *fundingExpiry) Acquire(ctx context.Context, kind string, id uint64) (context.Context, func(), error) {
	mutex := c.redis.NewMutex(fmt.Sprintf("wallet:lock:%s:%d", kind, id), redsync.WithExpiry(fundingLockLease), redsync.WithTries(1))
	if err := mutex.LockContext(ctx); err != nil {
		var taken *redsync.ErrTaken
		if errors.As(err, &taken) {
			return nil, nil, ErrFundingLockBusy
		}
		return nil, nil, fmt.Errorf("acquire funding business lock: %w", err)
	}
	leased, cancel := context.WithCancel(ctx)
	done := make(chan struct{})
	go func() {
		defer close(done)
		ticker := time.NewTicker(fundingLockRenew)
		defer ticker.Stop()
		for {
			select {
			case <-leased.Done():
				return
			case <-ticker.C:
				renewal, stop := context.WithTimeout(leased, fundingLockRenew)
				ok, err := mutex.ExtendContext(renewal)
				stop()
				if err != nil || !ok {
					slog.Warn("funding business lock renewal lost", "kind", kind, "biz_id", id, "error", err)
					cancel()
					return
				}
			}
		}
	}()
	var once sync.Once
	release := func() {
		once.Do(func() {
			cancel()
			<-done
			unlock, stop := context.WithTimeout(context.WithoutCancel(ctx), time.Second)
			defer stop()
			_, _ = mutex.UnlockContext(unlock)
		})
	}
	return leased, release, nil
}
func (c *fundingExpiry) SetDeadline(ctx context.Context, kind string, id uint64, expires uint64) error {
	key := c.redis.RealKey(fmt.Sprintf("wallet:expire:%s:%d", kind, id))
	if err := c.redis.Raw().Do(ctx, "SET", key, "1", "PXAT", strconv.FormatUint(expires, 10)).Err(); err != nil {
		return fmt.Errorf("create funding expiry hint: %w", err)
	}
	return nil
}

type expirySubscriptions struct {
	subs   []*redis.PubSub
	cancel context.CancelFunc
	done   chan struct{}
}

func (c *fundingExpiry) openSubscriptions(ctx context.Context, kind string, out chan<- uint64) (*expirySubscriptions, error) {
	db := 0
	if single := c.redis.GetSingleClient(); single != nil {
		db = single.Options().DB
	}
	channel := "__keyevent@" + strconv.Itoa(db) + "__:expired"
	watched, cancel := context.WithCancel(ctx)
	group := &expirySubscriptions{cancel: cancel, done: make(chan struct{})}
	var mu sync.Mutex
	subscribe := func(client redis.UniversalClient) error {
		sub := client.Subscribe(watched, channel)
		if _, err := sub.ReceiveTimeout(watched, fundingSubscribeTimeout); err != nil {
			_ = sub.Close()
			return err
		}
		mu.Lock()
		group.subs = append(group.subs, sub)
		mu.Unlock()
		return nil
	}
	if cluster := c.redis.GetClient(); cluster != nil {
		if err := cluster.ForEachMaster(watched, func(ctx context.Context, node *redis.Client) error {
			return subscribe(node)
		}); err != nil {
			cancel()
			for _, sub := range group.subs {
				_ = sub.Close()
			}
			return nil, err
		}
	} else if err := subscribe(c.redis.Raw()); err != nil {
		cancel()
		return nil, err
	}
	prefix := c.redis.RealKey("wallet:expire:" + kind + ":")
	var readers sync.WaitGroup
	for _, sub := range group.subs {
		readers.Add(1)
		go func(sub *redis.PubSub) {
			defer readers.Done()
			messages := sub.Channel()
			for {
				select {
				case <-watched.Done():
					return
				case message, ok := <-messages:
					if !ok {
						return
					}
					if !strings.HasPrefix(message.Payload, prefix) {
						continue
					}
					id, err := strconv.ParseUint(strings.TrimPrefix(message.Payload, prefix), 10, 64)
					if err != nil || id == 0 {
						continue
					}
					select {
					case out <- id:
					default:
						slog.Warn("funding expiry hint queue full; scan will compensate", "kind", kind, "biz_id", id)
					}
				}
			}
		}(sub)
	}
	go func() { readers.Wait(); close(group.done) }()
	return group, nil
}
func (g *expirySubscriptions) close() {
	g.cancel()
	for _, sub := range g.subs {
		_ = sub.Close()
	}
	<-g.done
}

func (c *fundingExpiry) Watch(ctx context.Context, kind string) (<-chan uint64, <-chan error, error) {
	ids := make(chan uint64, fundingExpiryBuffer)
	faults := make(chan error, 1)
	group, err := c.openSubscriptions(ctx, kind, ids)
	if err != nil {
		return nil, nil, fmt.Errorf("subscribe funding expirations: %w", err)
	}
	go func() {
		defer close(ids)
		defer close(faults)
		ticker := time.NewTicker(fundingTopologyRefresh)
		defer ticker.Stop()
		defer func() {
			if group != nil {
				group.close()
			}
		}()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				// 定期重建主节点订阅以跟随Cluster拓扑；通知窗口丢失由数据库扫描补偿。
				if group != nil {
					group.close()
					group = nil
				}
				group, err = c.openSubscriptions(ctx, kind, ids)
				if err != nil {
					select {
					case faults <- fmt.Errorf("refresh funding subscriptions: %w", err):
					default:
					}
				}
			}
		}
	}()
	return ids, faults, nil
}
