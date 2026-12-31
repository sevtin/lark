package config

import (
	"lark/pkg/conf"
	"lark/pkg/utils"
)

type Config struct {
	Redis    conf.Redis         `yaml:"redis"`
	Node     int                `yaml:"node"`
	Mysql    conf.Mysql         `yaml:"mysql"`
	Producer conf.KafkaProducer `yaml:"producer"`
	Consumer conf.KafkaConsumer `yaml:"consumer"`
}

func Load(path string) (*Config, error) {
	cfg := new(Config)
	if err := utils.ReadYAML(path, cfg); err != nil {
		return nil, err
	}
	return cfg, nil
}
