package config

import (
	"lark/pkg/conf"
	"lark/pkg/utils"
)

type Config struct {
	GRPC     GRPC               `yaml:"grpc"`
	Producer conf.KafkaProducer `yaml:"producer"`
	Consumer conf.KafkaConsumer `yaml:"consumer"`

	Node  int        `yaml:"node"`
	Redis conf.Redis `yaml:"redis"`

	Name          string     `yaml:"name"`
	InstanceID    string     `yaml:"instance_id"`
	IP            string     `yaml:"ip"`
	Port          int        `yaml:"port"`
	Namespace     string     `yaml:"namespace"`
	ServiceSecret string     `yaml:"service_secret"`
	Etcd          conf.Etcd  `yaml:"etcd"`
	Mysql         conf.Mysql `yaml:"mysql"`
}

// GRPC lists the outbound services required by this application.
type GRPC struct {
	User    conf.GRPCClient `yaml:"user"`
	History conf.GRPCClient `yaml:"history"`
}

func Load(path string) (*Config, error) {
	cfg := new(Config)
	if err := utils.ReadYAML(path, cfg); err != nil {
		return nil, err
	}
	return cfg, nil
}
