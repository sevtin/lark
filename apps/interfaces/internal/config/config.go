package config

import (
	"lark/pkg/conf"
	"lark/pkg/utils"
)

type Config struct {
	GRPC           GRPC           `yaml:"grpc"`
	Redis          conf.Redis     `yaml:"redis"`
	Token          conf.UserToken `yaml:"token"`
	IP             string         `yaml:"ip"`
	Port           int            `yaml:"port"`
	Namespace      string         `yaml:"namespace"`
	ServiceSecret  string         `yaml:"service_secret"`
	Etcd           conf.Etcd      `yaml:"etcd"`
	TrustedProxies []string       `yaml:"trusted_proxies"`
	AllowedOrigins []string       `yaml:"allowed_origins"`
}

// GRPC lists the outbound services required by this application.
type GRPC struct {
	Wallet       conf.GRPCClient `yaml:"wallet"`
	Red          conf.GRPCClient `yaml:"red"`
	User         conf.GRPCClient `yaml:"user"`
	Msg          conf.GRPCClient `yaml:"msg"`
	Friend       conf.GRPCClient `yaml:"friend"`
	Group        conf.GRPCClient `yaml:"group"`
	History      conf.GRPCClient `yaml:"history"`
	Conversation conf.GRPCClient `yaml:"conversation"`
	OSS          conf.GRPCClient `yaml:"oss"`
}

func Load(path string) (*Config, error) {
	cfg := &Config{}
	if err := utils.ReadYAML(path, cfg); err != nil {
		return nil, err
	}
	return cfg, nil
}
