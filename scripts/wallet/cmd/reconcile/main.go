// 只读核账及积压观测；结果只报告差异，不自动冲正资金。
package main

import (
	"context"
	"flag"
	"fmt"
	"github.com/bytedance/sonic"
	"lark/domain/query"
	"lark/pkg/common/xmysql"
	"lark/pkg/conf"
	"lark/pkg/utils"
	"os"
	"time"
)

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
func run() error {
	path := flag.String("cfg", "configs/wallet.yaml", "database config")
	flag.Parse()
	var cfg struct {
		Mysql conf.Mysql `yaml:"mysql"`
	}
	if err := utils.ReadYAML(*path, &cfg); err != nil {
		return fmt.Errorf("load configuration failed")
	}
	db, err := xmysql.NewClient(&cfg.Mysql)
	if err != nil {
		return err
	}
	pool, _ := db.DB()
	defer pool.Close()
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	tx, err := xmysql.BeginReadOnlyTx(ctx, db)
	if err != nil {
		return err
	}
	defer xmysql.Rollback(tx)
	audit, err := query.ReadWalletAuditTx(ctx, tx)
	if err != nil {
		return err
	}
	if err := xmysql.Commit(tx); err != nil {
		return err
	}
	text, err := sonic.MarshalString(audit)
	if err != nil {
		return err
	}
	fmt.Println(text)
	if audit.InvalidWallets+audit.InvalidEnvelopes+audit.InvalidTransfers+audit.InvalidFlows > 0 {
		return fmt.Errorf("funding audit found inconsistent facts; manual investigation required")
	}
	return nil
}
