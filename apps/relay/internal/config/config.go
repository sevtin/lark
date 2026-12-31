package config

import (
	"lark/pkg/conf"
	"lark/pkg/utils"
)

type Config struct {
	GRPC          GRPC               `yaml:"grpc"`
	Producer      conf.KafkaProducer `yaml:"producer"`
	Consumer      conf.KafkaConsumer `yaml:"consumer"`
	Etcd          conf.Etcd          `yaml:"etcd"`
	Namespace     string             `yaml:"namespace"`
	ServiceSecret string             `yaml:"service_secret"`
}

// GRPC lists the outbound services required by this application.
type GRPC struct {
	Group conf.GRPCClient `yaml:"group"`
}

func Load(path string) (*Config, error) {
	cfg := new(Config)
	if err := utils.ReadYAML(path, cfg); err != nil {
		return nil, err
	}
	return cfg, nil
}
