package xmysql

import (
	"context"
	"os"
	"testing"
	"time"

	"gopkg.in/yaml.v3"

	"lark/pkg/conf"
)

func testMysqlConfig(t *testing.T) conf.Mysql {
	t.Helper()
	path := os.Getenv("XMYSQL_TEST_CONFIG")
	if path == "" {
		t.Skip("set XMYSQL_TEST_CONFIG to test against an existing MySQL instance")
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var config struct {
		Mysql conf.Mysql `yaml:"mysql"`
	}
	if err := yaml.Unmarshal(raw, &config); err != nil {
		t.Fatal(err)
	}
	config.Mysql.MaxOpenConns = 1
	config.Mysql.MaxIdleConns = 1
	return config.Mysql
}

// Only SELECT is executed; the explicitly supplied database is never modified.
func TestInterpolatedParametersRoundTrip(t *testing.T) {
	config := testMysqlConfig(t)
	config.LogLevel = 1
	db, err := NewClient(&config)
	if err != nil {
		t.Fatal(err)
	}
	defer Close(db)
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	for _, input := range []string{"quote' double\" slash\\ NUL\x00 newline\n question? percent% utf8中文🙂", "", "x' OR 1=1 --"} {
		var text string
		var value uint64
		err := db.WithContext(ctx).Raw("SELECT ?, ?", input, ^uint64(0)).Row().Scan(&text, &value)
		if err != nil {
			t.Fatal(err)
		}
		if text != input || value != ^uint64(0) {
			t.Fatal("interpolation changed escaped text or uint64 precision")
		}
	}
}

// The same existing database stands in for both endpoints; this checks pool
// construction and routing, not replication or lag.
func TestReplicaReadRoundTrip(t *testing.T) {
	config := testMysqlConfig(t)
	config.Replicas = []conf.MysqlReplica{{
		Address: config.Address, Username: config.Username,
		Password: config.Password, Db: config.Db,
	}}
	db, err := NewClient(&config)
	if err != nil {
		t.Fatal(err)
	}
	defer Close(db)
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	var primary, replica int
	if err := UsePrimary(db).WithContext(ctx).Raw("SELECT 1 AS value").Scan(&primary).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.WithContext(ctx).Raw("SELECT 2 AS value").Scan(&replica).Error; err != nil {
		t.Fatal(err)
	}
	if primary != 1 || replica != 2 {
		t.Fatalf("MySQL primary or replica read failed: %d, %d", primary, replica)
	}
}
