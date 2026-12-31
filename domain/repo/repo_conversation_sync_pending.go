package repo

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/bytedance/sonic"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"lark/domain/po"
	"lark/pkg/common/xmysql"
)

// conversationSyncPendingWriteBatchSize 限制每批写入的待索引的会话变更记录数。
const conversationSyncPendingWriteBatchSize = 500

type ConversationSyncPendingRepository interface {
	EnqueueConversationsTx(ctx context.Context, tx *gorm.DB, convIDs []uint64) error
	EnqueueManyTx(ctx context.Context, tx *gorm.DB, uids []uint64, convID uint64) error
	EnqueueTx(ctx context.Context, tx *gorm.DB, uid uint64, convID uint64) error
	OldestAge(ctx context.Context) (time.Duration, bool, error)
	TakeTx(ctx context.Context, tx *gorm.DB, limit int) ([]*po.ConversationSyncPending, error)
	DeleteTx(ctx context.Context, tx *gorm.DB, rows []*po.ConversationSyncPending) error
}
type conversationSyncPendingRepository struct{ db *gorm.DB }

func NewConversationSyncPendingRepository(db *gorm.DB) ConversationSyncPendingRepository {
	return &conversationSyncPendingRepository{db: db}
}

func (r *conversationSyncPendingRepository) EnqueueTx(ctx context.Context, tx *gorm.DB, uid uint64, convID uint64) error {
	if tx == nil {
		return fmt.Errorf("enqueue sync change: %w", xmysql.ErrNoTransaction)
	}
	row := &po.ConversationSyncPending{Uid: uid, ConvId: convID}
	if err := tx.WithContext(ctx).Clauses(clause.OnConflict{DoNothing: true}).Create(row).Error; err != nil {
		return fmt.Errorf("enqueue sync change: %w", err)
	}
	return nil
}

// OldestAge 用数据库时钟观察已提交的最老待办，空队列与刚入队的零毫秒待办分开返回。
func (r *conversationSyncPendingRepository) OldestAge(ctx context.Context) (time.Duration, bool, error) {
	var millis int64
	err := xmysql.UsePrimary(r.db).WithContext(ctx).Model(&po.ConversationSyncPending{}).
		Select("CAST(GREATEST(0, UNIX_TIMESTAMP(CURRENT_TIMESTAMP(3)) - UNIX_TIMESTAMP(enqueued_at)) * 1000 AS SIGNED)").
		Order("enqueued_at,uid,conv_id").Limit(1).Row().Scan(&millis)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, false, nil
	}
	if err != nil {
		return 0, false, fmt.Errorf("read oldest pending sync change: %w", err)
	}
	return time.Duration(millis) * time.Millisecond, true, nil
}

func (r *conversationSyncPendingRepository) TakeTx(ctx context.Context, tx *gorm.DB, limit int) ([]*po.ConversationSyncPending, error) {
	if tx == nil {
		return nil, fmt.Errorf("claim pending sync changes: %w", xmysql.ErrNoTransaction)
	}
	var rows []*po.ConversationSyncPending
	// 只给实际领取的行分配 revision，暂时跳过的锁定行会留在队列中。
	if err := tx.WithContext(ctx).Select("uid,conv_id").
		Order("enqueued_at,uid,conv_id").Limit(limit).
		Clauses(clause.Locking{Strength: "UPDATE", Options: "SKIP LOCKED"}).
		Find(&rows).Error; err != nil {
		return nil, fmt.Errorf("claim pending sync changes: %w", err)
	}
	return rows, nil
}

func (r *conversationSyncPendingRepository) DeleteTx(ctx context.Context, tx *gorm.DB, rows []*po.ConversationSyncPending) error {
	if tx == nil {
		return fmt.Errorf("ack pending sync changes: %w", xmysql.ErrNoTransaction)
	}
	if len(rows) == 0 {
		return nil
	}
	keys := make([][2]uint64, len(rows))
	for i, row := range rows {
		keys[i] = [2]uint64{row.Uid, row.ConvId}
	}
	payload, err := sonic.MarshalString(keys)
	if err != nil {
		return fmt.Errorf("encode pending sync keys: %w", err)
	}
	// 大批量元组 IN 即使指定主键也可能扫描整表。由本批键驱动逐个主键查找，
	// 避免删除阶段重新等待 SKIP LOCKED 跳过的行。
	result := tx.WithContext(ctx).Exec(`
		DELETE p FROM JSON_TABLE(?, '$[*]' COLUMNS(
			uid BIGINT UNSIGNED PATH '$[0]', conv_id BIGINT UNSIGNED PATH '$[1]'
		)) AS batch
		STRAIGHT_JOIN conversation_sync_pending AS p
		ON p.uid=batch.uid AND p.conv_id=batch.conv_id`, payload)
	if result.Error != nil {
		return fmt.Errorf("ack pending sync changes: %w", result.Error)
	}
	if result.RowsAffected != int64(len(keys)) {
		return fmt.Errorf("ack pending sync changes: deleted %d of %d", result.RowsAffected, len(keys))
	}
	return nil
}

func (r *conversationSyncPendingRepository) EnqueueManyTx(ctx context.Context, tx *gorm.DB, uids []uint64, convID uint64) error {
	if tx == nil {
		return fmt.Errorf("enqueue batch sync changes: %w", xmysql.ErrNoTransaction)
	}
	if len(uids) == 0 {
		return nil
	}
	rows := make([]*po.ConversationSyncPending, len(uids))
	for i, uid := range uids {
		rows[i] = &po.ConversationSyncPending{Uid: uid, ConvId: convID}
	}
	if err := tx.WithContext(ctx).Clauses(clause.OnConflict{DoNothing: true}).CreateInBatches(rows, conversationSyncPendingWriteBatchSize).Error; err != nil {
		return fmt.Errorf("enqueue batch sync changes: %w", err)
	}
	return nil
}

// EnqueueConversationsTx 每个公共会话只登记一条共享变化，不展开接收成员。
func (r *conversationSyncPendingRepository) EnqueueConversationsTx(ctx context.Context, tx *gorm.DB, convIDs []uint64) error {
	if tx == nil {
		return xmysql.ErrNoTransaction
	}
	if len(convIDs) == 0 {
		return nil
	}
	rows := make([]*po.ConversationSyncPending, 0, len(convIDs))
	for _, id := range convIDs {
		rows = append(rows, &po.ConversationSyncPending{ConvId: id})
	}
	if err := tx.WithContext(ctx).Clauses(clause.OnConflict{DoNothing: true}).CreateInBatches(rows, conversationSyncPendingWriteBatchSize).Error; err != nil {
		return fmt.Errorf("enqueue shared conversation changes: %w", err)
	}
	return nil
}
