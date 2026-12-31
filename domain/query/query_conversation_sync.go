package query

import (
	"context"
	"fmt"

	"gorm.io/gorm"

	"lark/pkg/common/xmysql"
	dto "lark/pkg/proto/dto_group"
)

// ConversationSyncQuery is a read model across chat tables, not a table repository.
// Personal tombstones remain visible; shared changes must belong to an active relation.
type ConversationSyncQuery struct{ db *gorm.DB }

func NewConversationSyncQuery(db *gorm.DB) *ConversationSyncQuery {
	return &ConversationSyncQuery{db: db}
}
func (q *ConversationSyncQuery) Page(ctx context.Context, uid uint64, after uint64, through uint64, revision uint64, convID uint64, owner uint64, limit int) ([]*dto.ConversationSyncChange, error) {
	var rows []*dto.ConversationSyncChange
	if after >= through {
		return rows, nil
	}
	lookup := xmysql.UsePrimary(q.db).WithContext(ctx).Table("conversation_sync_change AS c").
		Select("c.uid,c.conv_id,c.revision").
		Where("c.uid IN ? AND c.revision>? AND c.revision<=?", []uint64{0, uid}, after, through)
	if revision > 0 {
		// 显式下界让 MySQL 缩小索引范围。同一版本内仍按会话和归属继续，不能跳过个人墓碑。
		lookup = lookup.Where("c.revision>=?", revision).
			Where("(c.revision,c.conv_id,c.uid)>(?,?,?)", revision, convID, owner)
	}
	// 先限定续页范围，再检查共享行归属，减少深页的关联查询。
	lookup = lookup.Where("c.uid=? OR EXISTS (SELECT 1 FROM user_conversation AS u WHERE u.uid=? AND u.conv_id=c.conv_id AND u.member_status=0 AND u.removed_ts=0)", uid, uid)
	if err := lookup.Order("c.revision,c.conv_id,c.uid").Limit(limit).Find(&rows).Error; err != nil {
		return nil, fmt.Errorf("page owned chat sync changes: %w", err)
	}
	return rows, nil
}
