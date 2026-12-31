package etcd

import (
	"context"
	"errors"
	"fmt"

	clientv3 "go.etcd.io/etcd/client/v3"

	"lark/pkg/common/xrpc/registry"
)

type watcher struct {
	registry    *Registry
	name        string
	ctx         context.Context
	cancel      context.CancelFunc
	unhook      func() bool
	stream      clientv3.WatchChan
	watchCancel context.CancelFunc
}

// Watch defers network I/O until Next. A snapshot at revision R is followed by
// a watch from R+1, so changes between the read and watch cannot be lost.
func (r *Registry) Watch(ctx context.Context, name string) (registry.Watcher, error) {
	if !validSegment(name) {
		return nil, fmt.Errorf("xrpc: invalid service name")
	}
	if r.ctx.Err() != nil {
		return nil, ErrClosed
	}
	ctx, cancel := context.WithCancel(ctx)
	w := &watcher{registry: r, name: name, ctx: ctx, cancel: cancel}
	w.unhook = context.AfterFunc(r.ctx, cancel)
	return w, nil
}

func (w *watcher) Stop() error {
	// Both standard-library functions are concurrent-safe and idempotent.
	w.cancel()
	w.unhook()
	return nil
}

func (w *watcher) Next() ([]*registry.ServiceInstance, error) {
	if err := w.ctx.Err(); err != nil {
		return nil, err
	}
	if w.stream == nil {
		return w.start()
	}
	for {
		select {
		case <-w.ctx.Done():
			return nil, w.ctx.Err()
		case response, ok := <-w.stream:
			if err := w.ctx.Err(); err != nil {
				return nil, err
			}
			if !ok {
				w.reset()
				return nil, errors.New("xrpc: etcd watch stream closed")
			}
			if err := response.Err(); err != nil {
				w.reset()
				return nil, err
			}
			if len(response.Events) == 0 {
				continue
			}
			ctx, cancel := context.WithTimeout(w.ctx, w.registry.opts.timeout)
			instances, _, err := w.snapshot(ctx)
			cancel()
			if err != nil {
				// The triggering event was consumed. The next call must load a
				// fresh snapshot even if no further events arrive.
				w.reset()
			}
			return instances, err
		}
	}
}

func (w *watcher) start() ([]*registry.ServiceInstance, error) {
	ctx, cancel := context.WithTimeout(w.ctx, w.registry.opts.timeout)
	defer cancel()
	instances, revision, err := w.snapshot(ctx)
	if err != nil {
		return nil, err
	}

	// Watch waits for server acknowledgement. Bound creation with ctx, while
	// keeping the established watch alive until Stop or registry shutdown.
	watchCtx, cancelWatch := context.WithCancel(clientv3.WithRequireLeader(w.ctx))
	stop := context.AfterFunc(ctx, cancelWatch)
	stream := w.registry.client.Watch(watchCtx, w.registry.serviceKey(w.name),
		clientv3.WithPrefix(), clientv3.WithRev(revision+1), clientv3.WithKeysOnly())
	stop()
	if err := ctx.Err(); err != nil {
		cancelWatch()
		return nil, err
	}
	w.stream = stream
	w.watchCancel = cancelWatch
	return instances, nil
}

func (w *watcher) snapshot(ctx context.Context) ([]*registry.ServiceInstance, int64, error) {
	response, err := w.registry.client.Get(ctx, w.registry.serviceKey(w.name), clientv3.WithPrefix())
	if err != nil {
		return nil, 0, err
	}
	if err := ctx.Err(); err != nil {
		return nil, 0, err
	}
	return decodeInstances(response, w.name), response.Header.Revision, nil
}

func (w *watcher) reset() {
	w.watchCancel()
	w.watchCancel = nil
	w.stream = nil
}
