package repo

import (
	"context"
	"fmt"
	"gorm.io/gorm"
	"lark/domain/po"
	"lark/pkg/common/xmysql"
)

type MessageChangeRepository interface {
	CreateTx(ctx context.Context, tx *gorm.DB, row *po.MessageChange) error
	CreateManyTx(ctx context.Context, tx *gorm.DB, rows []*po.MessageChange) error
	Page(ctx context.Context, convID uint64, uid uint64, after uint64, afterSeq uint64, through uint64, limit int) ([]*po.MessageChange, error)
}

// CreateManyTx用于有界批量数据准备，变化记录与源消息共用调用方事务。
func (r *messageChangeRepository) CreateManyTx(ctx context.Context, tx *gorm.DB, rows []*po.MessageChange) error {
	if tx == nil {
		return xmysql.ErrNoTransaction
	}
	if len(rows) == 0 {
		return nil
	}
	if err := tx.WithContext(ctx).CreateInBatches(rows, messageWriteBatchSize).Error; err != nil {
		return fmt.Errorf("create recoverable message change batch: %w", err)
	}
	return nil
}

type messageChangeRepository struct{ db *gorm.DB }

func NewMessageChangeRepository(db *gorm.DB) MessageChangeRepository {
	return &messageChangeRepository{db: db}
}
func (r *messageChangeRepository) CreateTx(ctx context.Context, tx *gorm.DB, row *po.MessageChange) error {
	if tx == nil {
		return xmysql.ErrNoTransaction
	}
	if err := tx.WithContext(ctx).Create(row).Error; err != nil {
		return fmt.Errorf("create recoverable message change: %w", err)
	}
	return nil
}
func (r *messageChangeRepository) Page(ctx context.Context, convID uint64, uid uint64, after uint64, afterSeq uint64, through uint64, limit int) ([]*po.MessageChange, error) {
	var rows []*po.MessageChange
	// 两个受众各自沿主键有界读取，再合并；不扫描其他成员的变化。
	err := xmysql.UsePrimary(r.db).WithContext(ctx).Raw(`SELECT conv_id,owner_uid,event_seq,msg_seq,created FROM (
 (SELECT conv_id,owner_uid,event_seq,msg_seq,created FROM message_change WHERE conv_id=? AND owner_uid=0 AND (event_seq>? OR (event_seq=? AND msg_seq>?)) AND event_seq<=? ORDER BY event_seq,msg_seq LIMIT ?)
 UNION ALL
 (SELECT conv_id,owner_uid,event_seq,msg_seq,created FROM message_change WHERE conv_id=? AND owner_uid=? AND (event_seq>? OR (event_seq=? AND msg_seq>?)) AND event_seq<=? ORDER BY event_seq,msg_seq LIMIT ?)
 ) AS changes ORDER BY event_seq,msg_seq LIMIT ?`, convID, after, after, afterSeq, through, limit, convID, uid, after, after, afterSeq, through, limit, limit).Scan(&rows).Error
	if err != nil {
		return nil, fmt.Errorf("page recoverable message changes: %w", err)
	}
	return rows, nil
}
