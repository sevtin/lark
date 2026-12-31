package conf

import "time"

// GRPCClient configures one outbound connection resolved by the service registry.
type GRPCClient struct {
	ServiceName string        `yaml:"service_name"`
	Timeout     time.Duration `yaml:"timeout"`
}
