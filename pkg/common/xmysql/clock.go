package xmysql

import (
	"context"
	"database/sql"
	"fmt"

	"gorm.io/gorm"
)

// NowMillis独立读取数据库当前时间；必须在取得业务主单锁之后调用才能判断受理截止时间。
// 调用方传入当前事务时，不额外占用连接，也不在context中隐式寻找事务。
func NowMillis(ctx context.Context, db *gorm.DB) (uint64, error) {
	if db == nil {
		return 0, ErrNoTransaction
	}
	var now uint64
	if err := UsePrimary(db).WithContext(ctx).Raw("SELECT CAST(UNIX_TIMESTAMP(CURRENT_TIMESTAMP(3))*1000 AS UNSIGNED)").Scan(&now).Error; err != nil {
		return 0, fmt.Errorf("read database time: %w", err)
	}
	return now, nil
}

// BeginReadOnlyTx为关联读固定主库REPEATABLE READ快照；Repository仍显式接收同一tx。
func BeginReadOnlyTx(ctx context.Context, db *gorm.DB) (*gorm.DB, error) {
	if db == nil {
		return nil, ErrNoTransaction
	}
	tx := UsePrimary(db).WithContext(ctx).Begin(&sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
	return tx, tx.Error
}
