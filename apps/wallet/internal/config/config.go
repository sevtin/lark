package config

import (
	"lark/pkg/conf"
	"lark/pkg/utils"
)

type Config struct {
	Name          string             `yaml:"name"`
	InstanceID    string             `yaml:"instance_id"`
	Node          int                `yaml:"node"`
	IP            string             `yaml:"ip"`
	Port          int                `yaml:"port"`
	Namespace     string             `yaml:"namespace"`
	ServiceSecret string             `yaml:"service_secret"`
	Mysql         conf.Mysql         `yaml:"mysql"`
	Redis         conf.Redis         `yaml:"redis"`
	Etcd          conf.Etcd          `yaml:"etcd"`
	Producer      conf.KafkaProducer `yaml:"producer"`
	GRPC          GRPC               `yaml:"grpc"`
	Simulated     bool               `yaml:"simulated"`
	Recharge      Recharge           `yaml:"recharge"`
}
type Recharge struct {
	AllowWithoutPayPassword bool `yaml:"allow_without_pay_password"`
}
type GRPC struct {
	User    conf.GRPCClient `yaml:"user"`
	Group   conf.GRPCClient `yaml:"group"`
	Friend  conf.GRPCClient `yaml:"friend"`
	History conf.GRPCClient `yaml:"history"`
}

func Load(path string) (*Config, error) {
	cfg := new(Config)
	if err := utils.ReadYAML(path, cfg); err != nil {
		return nil, err
	}
	return cfg, nil
}
