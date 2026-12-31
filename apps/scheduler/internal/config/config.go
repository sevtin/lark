package config

import (
	"fmt"
	"lark/pkg/conf"
	"os"

	"gopkg.in/yaml.v3"
)

type Config struct {
	Mysql         conf.Mysql `yaml:"mysql"`
	Namespace     string     `yaml:"namespace"`
	ServiceSecret string     `yaml:"service_secret"`
	Etcd          conf.Etcd  `yaml:"etcd"`
	GRPC          GRPC       `yaml:"grpc"`
}

type GRPC struct {
	Wallet conf.GRPCClient `yaml:"wallet"`
	Red    conf.GRPCClient `yaml:"red"`
}

func Load(path string) (Config, error) {
	var cfg Config
	data, err := os.ReadFile(path)
	if err != nil {
		return cfg, fmt.Errorf("read scheduler config: %w", err)
	}
	if err := yaml.Unmarshal(data, &cfg); err != nil {
		// YAML parser errors may contain configuration values.
		return cfg, fmt.Errorf("decode scheduler config %q: invalid YAML", path)
	}
	return cfg, nil
}
