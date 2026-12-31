package xmysql

import (
	"database/sql"
	"errors"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	mysqldriver "github.com/go-sql-driver/mysql"
	"gorm.io/gorm/logger"

	"lark/pkg/conf"
)

func TestInvalidClientConfig(t *testing.T) {
	for _, cfg := range []*conf.Mysql{
		nil, {}, {Address: "host", Db: "db", MaxIdleTime: -1},
		{Address: "host", Db: "db", Replicas: []conf.MysqlReplica{{Db: "db"}}},
	} {
		if client, err := NewClient(cfg); err == nil || client != nil {
			t.Fatalf("client = %v, error = %v", client, err)
		}
	}
}

func TestReplicaRoutingAndPoolLifecycle(t *testing.T) {
	primaryPool, primaryMock, err := sqlmock.New(sqlmock.MonitorPingsOption(true))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = primaryPool.Close() })
	replicaPool, replicaMock, err := sqlmock.New(sqlmock.MonitorPingsOption(true))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = replicaPool.Close() })
	primaryMock.ExpectQuery("SELECT VERSION\\(\\)").WillReturnRows(sqlmock.NewRows([]string{"version"}).AddRow("8.0.36"))
	primaryMock.ExpectPing()
	db, err := initializeDB(primaryPool, &conf.Mysql{MaxIdleConns: 1, MaxOpenConns: 2})
	if err != nil {
		t.Fatal(err)
	}
	replicaMock.ExpectQuery("SELECT VERSION\\(\\)").WillReturnRows(sqlmock.NewRows([]string{"version"}).AddRow("8.0.36"))
	replicaMock.ExpectPing()
	if err := registerReplicas(db, []*sql.DB{replicaPool}); err != nil {
		t.Fatal(err)
	}
	primaryMock.ExpectQuery("SELECT 1 AS value").WillReturnRows(sqlmock.NewRows([]string{"value"}).AddRow(1))
	replicaMock.ExpectQuery("SELECT 1 AS value").WillReturnRows(sqlmock.NewRows([]string{"value"}).AddRow(2))
	var primaryValue, replicaValue int
	if err := UsePrimary(db).Raw("SELECT 1 AS value").Row().Scan(&primaryValue); err != nil {
		t.Fatal(err)
	}
	if err := db.Raw("SELECT 1 AS value").Row().Scan(&replicaValue); err != nil {
		t.Fatalf("default read: %v; primary expectations: %v; replica expectations: %v",
			err, primaryMock.ExpectationsWereMet(), replicaMock.ExpectationsWereMet())
	}
	if primaryValue != 1 || replicaValue != 2 {
		t.Fatalf("read routing: primary=%d replica=%d", primaryValue, replicaValue)
	}
	replicaMock.ExpectQuery("SELECT 1 AS value").WillReturnRows(sqlmock.NewRows([]string{"value"}).AddRow(4))
	var afterPrimary int
	if err := db.Raw("SELECT 1 AS value").Row().Scan(&afterPrimary); err != nil || afterPrimary != 4 {
		t.Fatalf("explicit primary read changed the default route: %d, %v", afterPrimary, err)
	}
	type record struct{ Value int }
	primaryMock.ExpectQuery("SELECT .*records").WillReturnRows(sqlmock.NewRows([]string{"value"}).AddRow(5))
	replicaMock.ExpectQuery("SELECT .*records").WillReturnRows(sqlmock.NewRows([]string{"value"}).AddRow(6))
	var primaryRecords, replicaRecords []record
	if err := UsePrimary(db).Table("records").Find(&primaryRecords).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Table("records").Find(&replicaRecords).Error; err != nil {
		t.Fatal(err)
	}
	if len(primaryRecords) != 1 || primaryRecords[0].Value != 5 || len(replicaRecords) != 1 || replicaRecords[0].Value != 6 {
		t.Fatalf("GORM query routing: primary=%v replica=%v", primaryRecords, replicaRecords)
	}
	primaryMock.ExpectExec("UPDATE records").WillReturnResult(sqlmock.NewResult(0, 1))
	if err := db.Exec("UPDATE records SET value=1").Error; err != nil {
		t.Fatalf("write did not use primary: %v", err)
	}
	primaryMock.ExpectBegin()
	primaryMock.ExpectQuery("SELECT 1").WillReturnRows(sqlmock.NewRows([]string{"value"}).AddRow(3))
	primaryMock.ExpectCommit()
	tx, err := BeginTx(t.Context(), db)
	if err != nil {
		t.Fatal(err)
	}
	var transactionValue int
	if err := tx.Raw("SELECT 1").Row().Scan(&transactionValue); err != nil {
		t.Fatal(err)
	}
	if err := Commit(tx); transactionValue != 3 || err != nil {
		t.Fatalf("transaction used the wrong pool: %d, %v", transactionValue, err)
	}
	primaryMock.ExpectClose()
	replicaMock.ExpectClose()
	if err := Close(db); err != nil {
		t.Fatal(err)
	}
	if err := primaryMock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
	if err := replicaMock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

func TestInvalidLogLevel(t *testing.T) {
	for _, level := range []int{-1, int(logger.Info) + 1} {
		cfg := &conf.Mysql{Address: "127.0.0.1:1", Db: "test", LogLevel: level}
		if db, err := NewClient(cfg); db != nil || err == nil || !strings.Contains(err.Error(), "log level") {
			t.Fatalf("level = %d, db = %v, error = %v", level, db, err)
		}
	}
}

func TestPoolDurationOverflow(t *testing.T) {
	if strconv.IntSize < 64 {
		t.Skip("millisecond duration overflow requires a 64-bit int")
	}
	maxMillis := int64(1<<63-1) / int64(time.Millisecond)
	for _, name := range []string{"lifetime", "idle time"} {
		t.Run(name, func(t *testing.T) {
			cfg := &conf.Mysql{Address: "127.0.0.1:3306", Db: "test"}
			if name == "lifetime" {
				cfg.MaxLifetime = int(maxMillis + 1)
			} else {
				cfg.MaxIdleTime = int(maxMillis + 1)
			}
			if client, err := NewClient(cfg); client != nil || err == nil || !strings.Contains(err.Error(), "maximum duration") {
				t.Fatalf("client = %v, error = %v", client, err)
			}
		})
	}
}

func TestInitializeDBPoolLifecycle(t *testing.T) {
	failure := errors.New("connection failed")
	for _, name := range []string{"version failure", "ping failure", "success"} {
		t.Run(name, func(t *testing.T) {
			pool, mock, err := sqlmock.New(sqlmock.MonitorPingsOption(true))
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = pool.Close() })
			version := mock.ExpectQuery("SELECT VERSION\\(\\)")
			if name == "version failure" {
				version.WillReturnError(failure)
			} else {
				version.WillReturnRows(sqlmock.NewRows([]string{"version"}).AddRow("8.0.36"))
				ping := mock.ExpectPing()
				if name == "ping failure" {
					ping.WillReturnError(failure)
				}
			}
			mock.ExpectClose()
			db, err := initializeDB(pool, &conf.Mysql{MaxIdleConns: 1, MaxOpenConns: 2})
			if name == "success" {
				if err != nil || db == nil {
					t.Fatalf("db = %v, error = %v", db, err)
				}
				if pool.Stats().OpenConnections != 1 {
					t.Fatal("initialization did not retain the open connection")
				}
				if db.Logger != logger.Default {
					t.Fatal("omitting LogLevel must preserve GORM's default logger")
				}
				if UsePrimary(db) != db {
					t.Fatal("single-primary configuration must keep reads on the primary")
				}
				gotPool, err := db.DB()
				if err != nil {
					t.Fatal(err)
				}
				if gotPool != pool {
					t.Fatal("GORM returned a different connection pool")
				}
				if err := gotPool.Close(); err != nil {
					t.Fatal(err)
				}
			} else if db != nil || !errors.Is(err, failure) {
				t.Fatalf("db = %v, error = %v", db, err)
			}
			if err := mock.ExpectationsWereMet(); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestDSNRoundTripPreservesQueryTimeoutsAndCredentials(t *testing.T) {
	cfg := &conf.Mysql{Address: "127.0.0.1:3306", Username: "user", Password: "p@ss:/word", Db: "test/db"}
	parsed, err := mysqldriver.ParseDSN(mysqlDSN(cfg))
	if err != nil {
		t.Fatal(err)
	}
	if parsed.User != cfg.Username || parsed.Passwd != cfg.Password || parsed.DBName != cfg.Db {
		t.Fatal("DSN changed connection credentials or database name")
	}
	if parsed.Timeout != 5*time.Second {
		t.Fatalf("connect timeout = %v", parsed.Timeout)
	}
	if parsed.ReadTimeout != 0 || parsed.WriteTimeout != 0 {
		t.Fatal("DSN added an implicit timeout to caller-controlled queries")
	}
	if !parsed.InterpolateParams {
		t.Fatal("shared MySQL connections must enable driver parameter interpolation")
	}
	if !parsed.ParseTime || !strings.Contains(parsed.FormatDSN(), "charset=utf8mb4") {
		t.Fatal("DSN lost default encoding or time parsing")
	}
}

func TestReplicaDSNUsesIndependentCredentialsAndInheritedCharset(t *testing.T) {
	primary := &conf.Mysql{Address: "primary:3306", Username: "writer", Password: "primary-secret", Db: "chat", Charset: "utf8mb4"}
	replica := conf.MysqlReplica{Address: "replica:3306", Username: "reader", Password: "replica-secret", Db: "chat"}
	parsed, err := mysqldriver.ParseDSN(mysqlReplicaDSN(primary, replica))
	if err != nil {
		t.Fatal(err)
	}
	if parsed.Addr != replica.Address || parsed.User != replica.Username || parsed.Passwd != replica.Password ||
		parsed.DBName != replica.Db || !strings.Contains(parsed.FormatDSN(), "charset=utf8mb4") {
		t.Fatalf("replica DSN fields: address=%t username=%t password=%t database=%t charset=%t",
			parsed.Addr == replica.Address, parsed.User == replica.Username, parsed.Passwd == replica.Password,
			parsed.DBName == replica.Db, strings.Contains(parsed.FormatDSN(), "charset=utf8mb4"))
	}
	if parsed.ReadTimeout != 0 || parsed.WriteTimeout != 0 || parsed.Timeout != 5*time.Second {
		t.Fatal("replica DSN changed the connection timeout policy")
	}
}

func TestInterpolationKeepsUnsafeCharsetsOnPreparedParameters(t *testing.T) {
	for _, charset := range []string{"gbk", "big5", "cp932", "gb2312", "sjis", "utf8mb4,gbk"} {
		cfg, err := mysqldriver.ParseDSN(mysqlDSN(&conf.Mysql{Address: "localhost:3306", Db: "test", Charset: charset}))
		if err != nil || cfg.InterpolateParams {
			t.Fatalf("unsafe interpolation for %q: %v", charset, err)
		}
	}
	for _, charset := range []string{"", "utf8mb4", "utf8", "utf8mb3", "ascii", "latin1", "utf8mb4,utf8"} {
		cfg, err := mysqldriver.ParseDSN(mysqlDSN(&conf.Mysql{Address: "localhost:3306", Db: "test", Charset: charset}))
		if err != nil || !cfg.InterpolateParams {
			t.Fatalf("safe interpolation disabled for %q: %v", charset, err)
		}
	}
}
