// Package socialtest 为关系消息集成测试创建独立随机数据库，绝不初始化已有库。
package socialtest

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	driver "github.com/go-sql-driver/mysql"
	"gorm.io/driver/mysql"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"lark/pkg/utils"
)

func Databases(t *testing.T) (chat *gorm.DB, messages *gorm.DB) {
	t.Helper()
	raw := os.Getenv("SWALLOW_RELATION_TEST_DSN")
	if raw == "" {
		t.Skip("set SWALLOW_RELATION_TEST_DSN for isolated relation-message integration tests")
	}
	cfg, err := driver.ParseDSN(raw)
	if err != nil {
		t.Fatal(err)
	}
	cfg.DBName = ""
	cfg.MultiStatements = true
	cfg.ParseTime = true
	admin, err := gorm.Open(mysql.Open(cfg.FormatDSN()), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatal(err)
	}
	pool, _ := admin.DB()
	t.Cleanup(func() { _ = pool.Close() })
	_, file, _, _ := runtime.Caller(0)
	root := filepath.Join(filepath.Dir(file), "..", "..", "..")
	prefix := "relation_test_" + strings.ReplaceAll(utils.NewUUID(), "-", "")
	open := func(suffix string, schemas []string) *gorm.DB {
		name := prefix + suffix
		if err := admin.Exec("CREATE DATABASE `" + name + "` CHARACTER SET utf8mb4").Error; err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			if err := admin.Exec("DROP DATABASE `" + name + "`").Error; err != nil {
				t.Error(err)
			}
		})
		local := *cfg
		local.DBName = name
		db, err := gorm.Open(mysql.Open(local.FormatDSN()), &gorm.Config{SkipDefaultTransaction: true, Logger: logger.Default.LogMode(logger.Silent)})
		if err != nil {
			t.Fatal(err)
		}
		connection, _ := db.DB()
		t.Cleanup(func() { _ = connection.Close() })
		for _, schema := range schemas {
			raw, err := os.ReadFile(filepath.Join(root, "scripts", "mysql", schema))
			if err != nil {
				t.Fatal(err)
			}
			sql := strings.ReplaceAll(string(raw), "`chat`", "`"+name+"`")
			sql = strings.ReplaceAll(sql, "`message` DEFAULT CHARACTER", "`"+name+"` DEFAULT CHARACTER")
			sql = strings.ReplaceAll(sql, "USE `message`;", "USE `"+name+"`;")
			sql = strings.ReplaceAll(sql, "USE chat;", "USE `"+name+"`;")
			if err := db.Exec(sql).Error; err != nil {
				t.Fatalf("initialize %s: %v", schema, err)
			}
		}
		if err := db.Exec("INSERT INTO service_state(id,epoch) VALUES(1,?)", prefix).Error; err != nil {
			t.Fatalf("initialize relation test epoch: %v", err)
		}
		return db
	}
	chat = open("_chat", []string{"schema_user.sql", "schema_conversation.sql", "schema_friend.sql", "schema_group.sql", "schema_user_list.sql"})
	messages = open("_message", []string{"schema_message.sql", "schema_message_relation.sql"})
	return
}
