// Package etcd implements registry.Registrar and registry.Discovery using etcd v3.
package etcd

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"time"

	"go.etcd.io/etcd/api/v3/v3rpc/rpctypes"
	clientv3 "go.etcd.io/etcd/client/v3"

	"lark/pkg/common/xrpc/registry"
)

var (
	ErrClosed                        = errors.New("xrpc: registry is closed")
	ErrRegistered                    = errors.New("xrpc: service instance is already registered")
	_             registry.Registrar = (*Registry)(nil)
	_             registry.Discovery = (*Registry)(nil)
)

type options struct {
	namespace string
	ttl       time.Duration
	timeout   time.Duration
}

type Option func(*options)

func WithNamespace(namespace string) Option    { return func(o *options) { o.namespace = namespace } }
func WithTTL(ttl time.Duration) Option         { return func(o *options) { o.ttl = ttl } }
func WithTimeout(timeout time.Duration) Option { return func(o *options) { o.timeout = timeout } }

// Registry owns its registrations and watchers, but never owns the supplied client.
// Close it before closing the client. An instance has its own lease and heartbeat.
type Registry struct {
	client        *clientv3.Client
	opts          options
	ctx           context.Context
	cancel        context.CancelFunc
	mu            sync.Mutex
	closeDone     chan struct{}
	closeErr      error
	registrations map[string]*registration
}

func New(client *clientv3.Client, opts ...Option) (*Registry, error) {
	if client == nil {
		return nil, fmt.Errorf("xrpc: etcd client is required")
	}
	o := options{namespace: "/microservices", ttl: 15 * time.Second, timeout: 5 * time.Second}
	for _, option := range opts {
		option(&o)
	}
	o.namespace = strings.TrimRight(o.namespace, "/")
	if !strings.HasPrefix(o.namespace, "/") || o.ttl < time.Second || o.timeout <= 0 {
		return nil, fmt.Errorf("xrpc: absolute namespace, TTL >= 1s and positive timeout are required")
	}
	ctx, cancel := context.WithCancel(client.Ctx())
	return &Registry{client: client, opts: o, ctx: ctx, cancel: cancel, registrations: make(map[string]*registration)}, nil
}

func validSegment(s string) bool {
	return strings.TrimSpace(s) != "" && s != "." && s != ".." && !strings.ContainsAny(s, "/?#%\x00")
}

func (r *Registry) serviceKey(name string) string { return r.opts.namespace + "/" + name + "/" }

func (r *Registry) instanceKey(service *registry.ServiceInstance) (string, error) {
	if service == nil || !validSegment(service.Name) || !validSegment(service.ID) {
		return "", fmt.Errorf("xrpc: valid service name and instance ID are required")
	}
	return r.serviceKey(service.Name) + service.ID, nil
}

// Register performs the initial write synchronously. ctx bounds startup only;
// heartbeat lifetime is controlled by Deregister, Close, or the etcd client.
// A live instance ID cannot be replaced by another registration. Failed startup
// schedules bounded cleanup without extending ctx's deadline; the instance ID
// remains reserved until cleanup finishes.
func (r *Registry) Register(ctx context.Context, service *registry.ServiceInstance) error {
	requestCtx, requestCancel := context.WithTimeout(ctx, r.opts.timeout)
	defer requestCancel()
	if err := requestCtx.Err(); err != nil {
		return err
	}
	key, err := r.instanceKey(service)
	if err != nil {
		return err
	}
	if len(service.Endpoints) == 0 {
		return fmt.Errorf("xrpc: service endpoints are required")
	}
	value, err := json.Marshal(service)
	if err != nil {
		return err
	}
	r.mu.Lock()
	if r.closeDone != nil || r.ctx.Err() != nil {
		r.mu.Unlock()
		return ErrClosed
	}
	if _, ok := r.registrations[key]; ok {
		r.mu.Unlock()
		return ErrRegistered
	}
	lifetime, cancel := context.WithCancel(r.ctx)
	s := &registration{registry: r, ctx: lifetime, cancel: cancel, done: make(chan struct{}), key: key, value: string(value)}
	// Reserve the key before network I/O. Other instances can register and
	// shutdown can cancel this startup without waiting for a global lock.
	r.registrations[key] = s
	r.mu.Unlock()
	stop := context.AfterFunc(lifetime, requestCancel)
	defer stop()
	keepAlive, err := s.establish(requestCtx)
	if err == nil {
		err = requestCtx.Err()
	}
	if err == nil {
		err = lifetime.Err()
	}
	if err != nil {
		cancel()
		// Cleanup has its own bounded lifetime. It must not extend the startup
		// deadline; Close/Deregister can still wait for it through s.done.
		go s.finish()
		return err
	}
	go s.run(keepAlive)
	return nil
}

// Deregister stops recovery before revoking this instance's lease. It never
// deletes a key owned by another instance. Repeated deregistration is harmless.
// If ctx expires, cleanup continues and another call can wait for its result.
func (r *Registry) Deregister(ctx context.Context, service *registry.ServiceInstance) error {
	key, err := r.instanceKey(service)
	if err != nil {
		return err
	}
	r.mu.Lock()
	s := r.registrations[key]
	r.mu.Unlock()
	if s == nil {
		return nil
	}
	s.cancel()
	select {
	case <-s.done:
		return s.err
	case <-ctx.Done():
		return ctx.Err()
	}
}

// Close stops all watches and heartbeats and revokes owned leases. If etcd is
// unavailable, revocation returns an error and the leases expire by their TTL.
// Concurrent callers wait for the same cleanup and receive the same result.
func (r *Registry) Close() error {
	r.mu.Lock()
	if r.closeDone != nil {
		done := r.closeDone
		r.mu.Unlock()
		<-done
		return r.closeErr
	}
	r.closeDone = make(chan struct{})
	sessions := make([]*registration, 0, len(r.registrations))
	for _, s := range r.registrations {
		sessions = append(sessions, s)
	}
	r.mu.Unlock()
	r.cancel()
	var errs []error
	for _, s := range sessions {
		<-s.done
		errs = append(errs, s.err)
	}
	err := errors.Join(errs...)
	r.mu.Lock()
	r.closeErr = err
	close(r.closeDone)
	r.mu.Unlock()
	return err
}

func (r *Registry) GetService(ctx context.Context, name string) ([]*registry.ServiceInstance, error) {
	if !validSegment(name) {
		return nil, fmt.Errorf("xrpc: invalid service name")
	}
	if r.ctx.Err() != nil {
		return nil, ErrClosed
	}
	ctx, cancel := context.WithTimeout(ctx, r.opts.timeout)
	defer cancel()
	stop := context.AfterFunc(r.ctx, cancel)
	defer stop()
	response, err := r.client.Get(ctx, r.serviceKey(name), clientv3.WithPrefix())
	if err != nil {
		return nil, err
	}
	return decodeInstances(response, name), nil
}

// Decode each record independently: one malformed value must not prevent
// healthy instances or subsequent removals from reaching discovery clients.
func decodeInstances(response *clientv3.GetResponse, name string) []*registry.ServiceInstance {
	instances := make([]*registry.ServiceInstance, 0, len(response.Kvs))
	for _, kv := range response.Kvs {
		var instance registry.ServiceInstance
		if err := json.Unmarshal(kv.Value, &instance); err != nil {
			slog.Warn("xrpc: skipping invalid service record", "key", string(kv.Key), "error", err)
			continue
		}
		if instance.Name != name {
			continue
		}
		if !validSegment(instance.ID) || len(instance.Endpoints) == 0 {
			slog.Warn("xrpc: skipping incomplete service record", "key", string(kv.Key))
			continue
		}
		instances = append(instances, &instance)
	}
	return instances
}

type registration struct {
	registry   *Registry
	ctx        context.Context
	cancel     context.CancelFunc
	done       chan struct{}
	key, value string
	lease      clientv3.LeaseID // Owned by startup, then run, then finish.
	err        error            // Cleanup result, published by closing done.
}

// finish is called exactly once by startup failure or the heartbeat goroutine.
// Retain the reservation until cleanup completes so a late revoke cannot race
// another registration of the same instance in this registry.
func (s *registration) finish() {
	s.cancel()
	s.err = s.revoke(context.Background())
	if s.err != nil {
		slog.Warn("xrpc: etcd lease cleanup failed; waiting for TTL expiry", "key", s.key, "error", s.err)
	}
	r := s.registry
	r.mu.Lock()
	delete(r.registrations, s.key)
	close(s.done)
	r.mu.Unlock()
}

func (s *registration) establish(ctx context.Context) (<-chan *clientv3.LeaseKeepAliveResponse, error) {
	r := s.registry
	grant, err := r.client.Grant(ctx, int64(r.opts.ttl/time.Second))
	if err != nil {
		return nil, err
	}
	s.lease = grant.ID
	response, err := r.client.Txn(ctx).
		If(clientv3.Compare(clientv3.Version(s.key), "=", 0)).
		Then(clientv3.OpPut(s.key, s.value, clientv3.WithLease(s.lease))).Commit()
	if err == nil && !response.Succeeded {
		err = ErrRegistered
	}
	if err != nil {
		return nil, err
	}
	return r.client.KeepAlive(s.ctx, s.lease)
}

func (s *registration) revoke(ctx context.Context) error {
	if s.lease == 0 {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, s.registry.opts.timeout)
	defer cancel()
	_, err := s.registry.client.Revoke(ctx, s.lease)
	if err == nil || errors.Is(err, rpctypes.ErrLeaseNotFound) {
		s.lease = 0
		return nil
	}
	return err
}

func (s *registration) run(ch <-chan *clientv3.LeaseKeepAliveResponse) {
	defer s.finish()
	ticker := time.NewTicker(s.registry.opts.ttl / 2)
	defer ticker.Stop()
	for {
		select {
		case <-s.ctx.Done():
			return
		case _, ok := <-ch:
			// The SDK renews the lease and closes this channel on lease loss.
			if ok {
				continue
			}
			// Revoke first to avoid leaving a stale key attached to the old lease.
			_ = s.revoke(s.ctx)
			for s.ctx.Err() == nil {
				if !wait(s.ctx, time.Second) {
					return
				}
				ctx, cancel := context.WithTimeout(s.ctx, s.registry.opts.timeout)
				var err error
				ch, err = s.establish(ctx)
				cancel()
				if err == nil {
					break
				}
				_ = s.revoke(s.ctx)
				slog.Warn("xrpc: etcd re-registration failed", "key", s.key, "error", err)
			}
		case <-ticker.C:
			// Repair a manually deleted key without overwriting a different owner.
			ctx, cancel := context.WithTimeout(s.ctx, s.registry.opts.timeout)
			_, err := s.registry.client.Txn(ctx).
				If(clientv3.Compare(clientv3.Version(s.key), "=", 0)).
				Then(clientv3.OpPut(s.key, s.value, clientv3.WithLease(s.lease))).Commit()
			cancel()
			if err != nil && s.ctx.Err() == nil {
				slog.Warn("xrpc: etcd registration repair failed", "key", s.key, "error", err)
			}
		}
	}
}

func wait(ctx context.Context, duration time.Duration) bool {
	timer := time.NewTimer(duration)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-timer.C:
		return true
	}
}
