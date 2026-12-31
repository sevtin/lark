package xmysql

import (
	"context"
	"errors"

	"gorm.io/gorm"
)

var ErrNoTransaction = errors.New("transaction is required")

// BeginTx binds the request lifetime when the transaction is opened. Repositories
// receive this handle explicitly and do not need a context parameter.
func BeginTx(ctx context.Context, db *gorm.DB) (*gorm.DB, error) {
	tx := db.WithContext(ctx).Begin()
	return tx, tx.Error
}

func Commit(tx *gorm.DB) error {
	return tx.Commit().Error
}

func Rollback(tx *gorm.DB) error {
	return tx.Rollback().Error
}
