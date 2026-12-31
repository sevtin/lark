package conf

type Mysql struct {
	Address      string         `yaml:"address"`
	Username     string         `yaml:"username"`
	Password     string         `yaml:"password"`
	Db           string         `yaml:"db"`
	Replicas     []MysqlReplica `yaml:"replicas"`
	MaxOpenConns int            `yaml:"max_open_conns"`
	MaxIdleConns int            `yaml:"max_idle_conns"`
	MaxLifetime  int            `yaml:"max_lifetime"`
	MaxIdleTime  int            `yaml:"max_idle_time"`
	Charset      string         `yaml:"charset"`
	LogLevel     int            `yaml:"log_level"` // 0: GORM default; 1: silent, 2: error, 3: warn, 4: info.
}

// MysqlReplica is an independently authenticated read-only endpoint.
// Pool limits and log level are shared with the primary configuration.
type MysqlReplica struct {
	Address  string `yaml:"address"`
	Username string `yaml:"username"`
	Password string `yaml:"password"`
	Db       string `yaml:"db"`
	Charset  string `yaml:"charset"`
}
