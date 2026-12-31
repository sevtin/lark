// Package registry defines transport-independent service registration and discovery.
// The interfaces and instance model are adapted from go-kratos (MIT); see ../LICENSE.kratos.
package registry

import "context"

type Registrar interface {
	Register(context.Context, *ServiceInstance) error
	Deregister(context.Context, *ServiceInstance) error
}

type Discovery interface {
	GetService(context.Context, string) ([]*ServiceInstance, error)
	// Watch must honor context cancellation, including during watcher creation.
	Watch(context.Context, string) (Watcher, error)
}

// Watcher returns a complete snapshot on its first Next call (including an empty
// snapshot), then whenever instances change. Stop must unblock Next and be safe
// to call concurrently and more than once. Next is called by one goroutine at a time.
type Watcher interface {
	Next() ([]*ServiceInstance, error)
	Stop() error
}

// ServiceInstance endpoints use URLs such as grpc://127.0.0.1:9000.
// ID must be unique within a service name and registry namespace.
type ServiceInstance struct {
	ID        string            `json:"id"`
	Name      string            `json:"name"`
	Version   string            `json:"version"`
	Metadata  map[string]string `json:"metadata"`
	Endpoints []string          `json:"endpoints"`
}
