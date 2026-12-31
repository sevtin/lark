package config

import (
	"lark/pkg/conf"
	"lark/pkg/utils"
)

type Config struct {
	GRPC GRPC `yaml:"grpc"`

	Name          string             `yaml:"name"`
	InstanceID    string             `yaml:"instance_id"`
	IP            string             `yaml:"ip"`
	Port          int                `yaml:"port"`
	Namespace     string             `yaml:"namespace"`
	ServiceSecret string             `yaml:"service_secret"`
	Etcd          conf.Etcd          `yaml:"etcd"`
	Redis         conf.Redis         `yaml:"redis"`
	Mysql         conf.Mysql         `yaml:"mysql"`
	Consumer      conf.KafkaConsumer `yaml:"consumer"`
}

// GRPC lists the outbound services required by this application.
type GRPC struct {
	History conf.GRPCClient `yaml:"history"`
}

func Load(path string) (*Config, error) {
	cfg := new(Config)
	if err := utils.ReadYAML(path, cfg); err != nil {
		return nil, err
	}
	return cfg, nil
}
