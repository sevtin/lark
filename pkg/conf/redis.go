package conf

import "time"

type Redis struct {
	Address      []string      `yaml:"address"`
	Db           int           `yaml:"db"`
	Username     string        `yaml:"username"`
	Password     string        `yaml:"password"`
	Prefix       string        `yaml:"prefix"`
	Single       bool          `yaml:"single"`
	DialTimeout  time.Duration `yaml:"dial_timeout"`
	ReadTimeout  time.Duration `yaml:"read_timeout"`
	WriteTimeout time.Duration `yaml:"write_timeout"`
}
