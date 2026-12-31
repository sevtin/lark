package repo

import (
	"context"
	"fmt"
	"strings"
	"time"

	"gorm.io/gorm"

	"lark/domain/po"
)

type ConversationPublicActivityRepository interface {
	UpsertBatch(ctx context.Context, rows []po.ConversationPublicActivity) error
}

type conversationPublicActivityRepository struct {
	db  *gorm.DB
	now func() time.Time
}

func NewConversationPublicActivityRepository(db *gorm.DB) ConversationPublicActivityRepository {
	return &conversationPublicActivityRepository{db: db, now: time.Now}
}

// 先更新字段，最后推进事件水位；较旧的MQ重投和并发回填不能覆盖新快照。
func (r *conversationPublicActivityRepository) UpsertBatch(ctx context.Context, rows []po.ConversationPublicActivity) error {
	for batch := range activityChunks(rows) {
		const columns = "conv_id,source_epoch,msg_seq,event_seq,preview_msg_seq,preview_visible_from_seq,preview_srv_ts,refreshed_ts"
		var values strings.Builder
		args := make([]any, 0, len(batch)*8)
		refreshedTs := uint64(r.now().UnixMilli())
		for i, row := range batch {
			if i > 0 {
				values.WriteByte(',')
			}
			values.WriteString("(?,?,?,?,?,?,?,?)")
			args = append(args, row.ConvId, row.SourceEpoch, row.MsgSeq, row.EventSeq,
				row.PreviewMsgSeq, row.PreviewVisibleFromSeq, row.PreviewSrvTs, refreshedTs)
		}
		const newer = "source_epoch<>VALUES(source_epoch) OR event_seq<=VALUES(event_seq)"
		query := "INSERT INTO conversation_public_activity (" + columns + ") VALUES " + values.String() +
			" ON DUPLICATE KEY UPDATE " +
			"msg_seq=IF(" + newer + ",VALUES(msg_seq),msg_seq)," +
			"preview_msg_seq=IF(" + newer + ",VALUES(preview_msg_seq),preview_msg_seq)," +
			"preview_visible_from_seq=IF(" + newer + ",VALUES(preview_visible_from_seq),preview_visible_from_seq)," +
			"preview_srv_ts=IF(" + newer + ",VALUES(preview_srv_ts),preview_srv_ts)," +
			"refreshed_ts=IF(" + newer + ",VALUES(refreshed_ts),refreshed_ts)," +
			"event_seq=IF(source_epoch=VALUES(source_epoch),GREATEST(event_seq,VALUES(event_seq)),VALUES(event_seq))," +
			"source_epoch=VALUES(source_epoch)"
		if err := r.db.WithContext(ctx).Exec(query, args...).Error; err != nil {
			return fmt.Errorf("upsert public conversation activity: %w", err)
		}
	}
	return nil
}
