package xmysql

import (
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	mysqldriver "github.com/go-sql-driver/mysql"
	"gorm.io/driver/mysql"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
	"gorm.io/plugin/dbresolver"

	"lark/pkg/conf"
)

// NewClient routes ordinary reads to replicas when configured. Writes and
// transactions use the primary; UsePrimary forces a current read when needed.
func NewClient(cfg *conf.Mysql) (*gorm.DB, error) {
	if cfg == nil || cfg.Address == "" || cfg.Db == "" {
		return nil, errors.New("mysql address and database are required")
	}
	if cfg.MaxOpenConns < 0 || cfg.MaxIdleConns < 0 || cfg.MaxLifetime < 0 || cfg.MaxIdleTime < 0 {
		return nil, errors.New("mysql pool settings must not be negative")
	}
	if cfg.LogLevel != 0 && (cfg.LogLevel < int(logger.Silent) || cfg.LogLevel > int(logger.Info)) {
		return nil, errors.New("mysql log level must be 0 (default) or 1 through 4")
	}
	const maxDurationMillis = int64(1<<63-1) / int64(time.Millisecond)
	if int64(cfg.MaxLifetime) > maxDurationMillis || int64(cfg.MaxIdleTime) > maxDurationMillis {
		return nil, errors.New("mysql pool lifetime and idle time exceed maximum duration")
	}
	for index, replica := range cfg.Replicas {
		if replica.Address == "" || replica.Db == "" {
			return nil, fmt.Errorf("mysql replica %d address and database are required", index)
		}
	}
	pool, err := sql.Open("mysql", mysqlDSN(cfg))
	if err != nil {
		return nil, fmt.Errorf("open mysql pool: %w", err)
	}
	db, err := initializeDB(pool, cfg)
	if err != nil || len(cfg.Replicas) == 0 {
		return db, err
	}

	replicaPools := make([]*sql.DB, 0, len(cfg.Replicas))
	defer func() {
		if err != nil {
			for _, replicaPool := range replicaPools {
				_ = replicaPool.Close()
			}
			_ = pool.Close()
		}
	}()
	for index, replica := range cfg.Replicas {
		var replicaPool *sql.DB
		replicaPool, err = sql.Open("mysql", mysqlReplicaDSN(cfg, replica))
		if err != nil {
			return nil, fmt.Errorf("open mysql replica %d pool: %w", index, err)
		}
		configurePool(replicaPool, cfg)
		replicaPools = append(replicaPools, replicaPool)
	}
	err = registerReplicas(db, replicaPools)
	if err != nil {
		return nil, fmt.Errorf("initialize mysql replicas: %w", err)
	}
	return db, nil
}

func registerReplicas(db *gorm.DB, pools []*sql.DB) error {
	replicas := make([]gorm.Dialector, 0, len(pools))
	for _, pool := range pools {
		replicas = append(replicas, mysql.New(mysql.Config{Conn: pool}))
	}
	return db.Use(dbresolver.Register(dbresolver.Config{Replicas: replicas}))
}

// initializeDB takes ownership of pool, including cleanup if initialization fails.
func initializeDB(pool *sql.DB, cfg *conf.Mysql) (*gorm.DB, error) {
	configurePool(pool, cfg)
	opts := &gorm.Config{}
	if cfg.LogLevel != 0 {
		opts.Logger = logger.Default.LogMode(logger.LogLevel(cfg.LogLevel))
	}
	db, err := gorm.Open(mysql.New(mysql.Config{Conn: pool}), opts)
	if err != nil {
		_ = pool.Close()
		return nil, fmt.Errorf("open mysql: %w", err)
	}
	return db, nil
}

func configurePool(pool *sql.DB, cfg *conf.Mysql) {
	pool.SetMaxOpenConns(cfg.MaxOpenConns)
	pool.SetMaxIdleConns(cfg.MaxIdleConns)
	pool.SetConnMaxLifetime(time.Duration(cfg.MaxLifetime) * time.Millisecond)
	pool.SetConnMaxIdleTime(time.Duration(cfg.MaxIdleTime) * time.Millisecond)
}

// UsePrimary selects the primary for a query that requires current state.
// Ordinary reads use replicas when configured; transactions already use the primary.
func UsePrimary(db *gorm.DB) *gorm.DB {
	if _, ok := db.Config.Plugins["gorm:db_resolver"]; !ok {
		return db
	}
	return db.Session(&gorm.Session{}).Clauses(dbresolver.Write)
}

// Close releases every pool owned by NewClient, including replica pools.
func Close(db *gorm.DB) error {
	plugin, ok := db.Config.Plugins["gorm:db_resolver"]
	if !ok {
		pool, err := db.DB()
		if err != nil {
			return err
		}
		return pool.Close()
	}
	resolver, ok := plugin.(*dbresolver.DBResolver)
	if !ok {
		return errors.New("unexpected mysql resolver plugin type")
	}
	seen := make(map[*sql.DB]bool)
	var closeErrors []error
	err := resolver.Call(func(connPool gorm.ConnPool) error {
		pool, ok := connPool.(*sql.DB)
		if !ok {
			closeErrors = append(closeErrors, fmt.Errorf("mysql resolver has unexpected pool type %T", connPool))
			return nil
		}
		if !seen[pool] {
			seen[pool] = true
			closeErrors = append(closeErrors, pool.Close())
		}
		return nil
	})
	return errors.Join(append(closeErrors, err)...)
}

// mysqlDSN sets a dial timeout; it does not bound the full initialization process.
// Query deadlines belong to the caller's context, following the driver's default
// of no implicit socket read or write timeout.
func mysqlDSN(cfg *conf.Mysql) string {
	charset := cfg.Charset
	if charset == "" {
		charset = "utf8mb4"
	}
	dsn := mysqldriver.NewConfig()
	dsn.User, dsn.Passwd, dsn.Net, dsn.Addr, dsn.DBName = cfg.Username, cfg.Password, "tcp", cfg.Address, cfg.Db
	dsn.ParseTime, dsn.Loc = true, time.Local
	// Driver interpolation avoids a prepare/execute/close round trip for each query.
	dsn.InterpolateParams = interpolationSafeCharset(charset)
	dsn.Params = map[string]string{"charset": charset}
	dsn.Timeout = 5 * time.Second
	return dsn.FormatDSN()
}

func mysqlReplicaDSN(primary *conf.Mysql, replica conf.MysqlReplica) string {
	charset := replica.Charset
	if charset == "" {
		charset = primary.Charset
	}
	return mysqlDSN(&conf.Mysql{
		Address: replica.Address, Username: replica.Username,
		Password: replica.Password, Db: replica.Db, Charset: charset,
	})
}

// Keep prepared parameters for other encodings: SET NAMES does not make the
// driver's byte escaping safe for every multibyte character set.
func interpolationSafeCharset(charset string) bool {
	for _, name := range strings.Split(charset, ",") {
		switch strings.ToLower(strings.TrimSpace(name)) {
		case "utf8", "utf8mb3", "utf8mb4", "ascii", "latin1":
		default:
			return false
		}
	}
	return true
}
