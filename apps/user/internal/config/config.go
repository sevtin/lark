package config

import (
	"lark/pkg/conf"
	"lark/pkg/utils"
)

type AppConfig struct {
	ResourceURL string `yaml:"resource_url"`
	APIURL      string `yaml:"api_url"`
}

type Config struct {
	AppConfig     AppConfig      `yaml:"app_config"`
	Name          string         `yaml:"name"`
	InstanceID    string         `yaml:"instance_id"`
	Node          int            `yaml:"node"`
	IP            string         `yaml:"ip"`
	Port          int            `yaml:"port"`
	Namespace     string         `yaml:"namespace"`
	ServiceSecret string         `yaml:"service_secret"`
	Mysql         conf.Mysql     `yaml:"mysql"`
	Redis         conf.Redis     `yaml:"redis"`
	Etcd          conf.Etcd      `yaml:"etcd"`
	Token         conf.UserToken `yaml:"token"`
	WsToken       conf.WsToken   `yaml:"ws_token"`
	Code          Code           `yaml:"code"`
}
type Code struct {
	Mode            string `yaml:"mode"`
	DevelopmentCode string `yaml:"development_code"`
	Endpoint        string `yaml:"endpoint"`
	Secret          string `yaml:"secret"`
}

func Load(path string) (*Config, error) {
	cfg := &Config{}
	if err := utils.ReadYAML(path, cfg); err != nil {
		return nil, err
	}
	return cfg, nil
}
