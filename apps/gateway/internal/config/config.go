package config

import (
	"lark/pkg/conf"
	"lark/pkg/utils"
)

type Config struct {
	WebSocket conf.WsServer `yaml:"websocket"`
	WsToken   conf.WsToken  `yaml:"ws_token"`
	// 消费组须按gateway实例独立配置，才能收到完整广播。
	Consumer conf.KafkaConsumer `yaml:"consumer"`
}

func Load(path string) (*Config, error) {
	cfg := new(Config)
	if err := utils.ReadYAML(path, cfg); err != nil {
		return nil, err
	}
	return cfg, nil
}
