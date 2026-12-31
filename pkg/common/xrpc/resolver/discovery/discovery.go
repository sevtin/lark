// Package discovery implements a connection-scoped native gRPC resolver.
// Adapted from Kratos discovery's interface layout; see ../../LICENSE.kratos.
package discovery

import (
	"context"
	"fmt"
	"net"
	"net/url"
	"strconv"
	"strings"
	"time"

	"google.golang.org/grpc/resolver"

	"lark/pkg/common/xrpc/registry"
)

const Scheme = "discovery"

type builder struct{ discovery registry.Discovery }

// NewBuilder avoids global resolver registration, so connections can use
// different registries or namespaces for the same service name.
func NewBuilder(d registry.Discovery) resolver.Builder { return &builder{discovery: d} }

func (*builder) Scheme() string { return Scheme }

func (b *builder) Build(target resolver.Target, cc resolver.ClientConn, _ resolver.BuildOptions) (resolver.Resolver, error) {
	name := target.Endpoint()
	if b.discovery == nil || strings.TrimSpace(name) == "" || name == "." || name == ".." || strings.ContainsAny(name, "/?#%\x00") || target.URL.Host != "" || target.URL.RawQuery != "" || target.URL.Fragment != "" {
		return nil, fmt.Errorf("xrpc: expected discovery:///service-name")
	}
	ctx, cancel := context.WithCancel(context.Background())
	r := &serviceResolver{ctx: ctx, cancel: cancel, cc: cc, discovery: b.discovery, name: name, done: make(chan struct{})}
	go r.run()
	return r, nil
}

type serviceResolver struct {
	ctx       context.Context
	cancel    context.CancelFunc
	cc        resolver.ClientConn
	discovery registry.Discovery
	name      string
	done      chan struct{}
}

func (r *serviceResolver) ResolveNow(resolver.ResolveNowOptions) {} // Watch supplies updates.

func (r *serviceResolver) Close() {
	r.cancel()
	<-r.done
}

// Watch creation and recovery run asynchronously: an unavailable registry must
// not block grpc.NewClient or prevent it from recovering later.
func (r *serviceResolver) run() {
	defer close(r.done)
	for r.ctx.Err() == nil {
		w, err := r.discovery.Watch(r.ctx, r.name)
		if err == nil && w == nil {
			err = fmt.Errorf("xrpc: discovery returned a nil watcher")
		}
		if err == nil {
			err = r.watch(w)
		}
		if r.ctx.Err() != nil {
			return
		}
		r.cc.ReportError(err)
		timer := time.NewTimer(time.Second)
		select {
		case <-r.ctx.Done():
			timer.Stop()
			return
		case <-timer.C:
		}
	}
}

func (r *serviceResolver) watch(w registry.Watcher) error {
	// Stop unblocks Next even for implementations that require explicit cleanup.
	stop := context.AfterFunc(r.ctx, func() { _ = w.Stop() })
	defer stop()
	defer w.Stop()
	for r.ctx.Err() == nil {
		instances, err := w.Next()
		if err != nil {
			return err
		}
		if r.ctx.Err() != nil {
			return r.ctx.Err()
		}
		if err := r.cc.UpdateState(resolver.State{Endpoints: endpoints(instances)}); err != nil {
			r.cc.ReportError(err)
		}
	}
	return r.ctx.Err()
}

// Each instance has one balancing weight, regardless of how many addresses it
// advertises. Native gRPC picks an address within each endpoint and balances
// across endpoints. Empty snapshots deliberately clear removed instances.
func endpoints(instances []*registry.ServiceInstance) []resolver.Endpoint {
	unique := make(map[string]struct{})
	result := make([]resolver.Endpoint, 0, len(instances))
	for _, instance := range instances {
		if instance == nil {
			continue
		}
		var addresses []resolver.Address
		for _, endpoint := range instance.Endpoints {
			u, err := url.Parse(endpoint)
			if err != nil || u.Scheme != "grpc" || u.User != nil || (u.Path != "" && u.Path != "/") || u.Fragment != "" {
				continue
			}
			host, port, err := net.SplitHostPort(u.Host)
			n, portErr := strconv.Atoi(port)
			if err != nil || portErr != nil || strings.TrimSpace(host) == "" || n < 1 || n > 65535 {
				continue
			}
			if _, exists := unique[u.Host]; exists {
				continue
			}
			unique[u.Host] = struct{}{}
			addresses = append(addresses, resolver.Address{Addr: u.Host})
		}
		if len(addresses) != 0 {
			result = append(result, resolver.Endpoint{Addresses: addresses})
		}
	}
	return result
}
