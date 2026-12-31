package repo

import (
	"context"
	"fmt"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"lark/domain/po"
	"lark/pkg/common/xmysql"
	dto "lark/pkg/proto/dto_group"
)

type ConversationSyncChangeRepository interface {
	Page(ctx context.Context, uid uint64, after uint64, through uint64, revision uint64, convID uint64, owner uint64, limit int) ([]*dto.ConversationSyncChange, error)
	UpsertTx(ctx context.Context, tx *gorm.DB, rows []*po.ConversationSyncChange) error
}
type conversationSyncChangeRepository struct{ db *gorm.DB }

func NewConversationSyncChangeRepository(db *gorm.DB) ConversationSyncChangeRepository {
	return &conversationSyncChangeRepository{db: db}
}
func (r *conversationSyncChangeRepository) UpsertTx(ctx context.Context, tx *gorm.DB, rows []*po.ConversationSyncChange) error {
	if tx == nil {
		return fmt.Errorf("index sync changes: %w", xmysql.ErrNoTransaction)
	}
	if len(rows) == 0 {
		return nil
	}
	if err := tx.WithContext(ctx).Clauses(clause.OnConflict{DoUpdates: clause.AssignmentColumns([]string{"revision"})}).Create(rows).Error; err != nil {
		return fmt.Errorf("index sync changes: %w", err)
	}
	return nil
}

// Page bounds work even when most shared changes belong to other users. The caller
// saves the last scanned tuple, including filtered rows, so unrelated traffic cannot force full sync.
func (r *conversationSyncChangeRepository) Page(ctx context.Context, uid uint64, after uint64, through uint64, revision uint64, convID uint64, owner uint64, limit int) ([]*dto.ConversationSyncChange, error) {
	var rows []*dto.ConversationSyncChange
	if after >= through || limit <= 0 {
		return rows, nil
	}
	db := xmysql.UsePrimary(r.db).WithContext(ctx)
	ownerPage := func(candidateUID uint64) *gorm.DB {
		q := db.Model(&po.ConversationSyncChange{}).Select("uid,conv_id,revision").
			Where("uid=? AND revision>? AND revision<=?", candidateUID, after, through)
		if revision > after {
			// 固定UID后，只有排序在游标UID之后的一路可以保留相同的会话位置。
			if candidateUID > owner {
				q = q.Where("(revision>? OR (revision=? AND conv_id>=?))", revision, revision, convID)
			} else {
				q = q.Where("(revision>? OR (revision=? AND conv_id>?))", revision, revision, convID)
			}
		}
		return q.Order("revision,conv_id").Limit(limit)
	}
	shared := ownerPage(0)
	if uid == 0 {
		if err := shared.Find(&rows).Error; err != nil {
			return nil, fmt.Errorf("page shared sync change candidates: %w", err)
		}
		return rows, nil
	}
	// 同一条语句读取两个有序索引范围，合并前每路最多读取一页。
	if err := db.Raw(`
		SELECT uid,conv_id,revision
		FROM ((?) UNION ALL (?)) AS candidates
		ORDER BY revision,conv_id,uid LIMIT ?
	`, shared, ownerPage(uid), limit).Scan(&rows).Error; err != nil {
		return nil, fmt.Errorf("page sync change candidates: %w", err)
	}
	return rows, nil
}
