// Package xrpc adds registration, discovery and balancing to native gRPC.
package xrpc

import (
	"fmt"
	"net/url"
	"strings"

	"google.golang.org/grpc"

	"lark/pkg/common/xrpc/registry"
	"lark/pkg/common/xrpc/resolver/discovery"
)

// NewClient creates an independent, lazy gRPC connection to a discovered service.
// Callers supply transport credentials (TLS or insecure) and close the connection.
// Options are applied last, allowing a different default balancing policy.
// For direct grpc.NewClient use, install discovery.NewBuilder with WithResolvers
// and configure a balancing policy explicitly.
func NewClient(service string, d registry.Discovery, opts ...grpc.DialOption) (*grpc.ClientConn, error) {
	if d == nil || strings.TrimSpace(service) == "" || service == "." || service == ".." || strings.ContainsAny(service, "/?#%\x00") {
		return nil, fmt.Errorf("xrpc: discovery and a valid service name are required")
	}
	options := []grpc.DialOption{
		grpc.WithResolvers(discovery.NewBuilder(d)),
		grpc.WithDefaultServiceConfig(`{"loadBalancingConfig":[{"round_robin":{}}]}`),
	}
	target := discovery.Scheme + ":///" + url.PathEscape(service)
	return grpc.NewClient(target, append(options, opts...)...)
}
