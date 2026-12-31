package repo

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"gorm.io/gorm"

	"lark/domain/po"
)

const activityWriteBatchSize = 100

func activityChunks[T any](rows []T) func(func([]T) bool) {
	return func(yield func([]T) bool) {
		for batch := range slices.Chunk(rows, activityWriteBatchSize) {
			if !yield(batch) {
				return
			}
		}
	}
}

type ConversationPersonalActivityRepository interface {
	UpsertBatch(ctx context.Context, rows []po.ConversationPersonalActivity) error
}

type conversationPersonalActivityRepository struct {
	db  *gorm.DB
	now func() time.Time
}

func NewConversationPersonalActivityRepository(db *gorm.DB) ConversationPersonalActivityRepository {
	return &conversationPersonalActivityRepository{db: db, now: time.Now}
}

// 个人删除只推进 state_ver；按事件水位、个人版本组成的元组拒绝旧快照。
func (r *conversationPersonalActivityRepository) UpsertBatch(ctx context.Context, rows []po.ConversationPersonalActivity) error {
	for batch := range activityChunks(rows) {
		const columns = "uid,conv_id,source_epoch,source_event_seq,source_state_ver,has_deletes,preview_msg_seq,preview_visible_from_seq,preview_srv_ts,refreshed_ts"
		var values strings.Builder
		args := make([]any, 0, len(batch)*10)
		refreshedTs := uint64(r.now().UnixMilli())
		for i, row := range batch {
			if i > 0 {
				values.WriteByte(',')
			}
			values.WriteString("(?,?,?,?,?,?,?,?,?,?)")
			args = append(args, row.Uid, row.ConvId, row.SourceEpoch, row.SourceEventSeq, row.SourceStateVer,
				row.HasDeletes, row.PreviewMsgSeq,
				row.PreviewVisibleFromSeq, row.PreviewSrvTs, refreshedTs)
		}
		const newer = "source_epoch<>VALUES(source_epoch) OR source_event_seq<VALUES(source_event_seq) OR (source_event_seq=VALUES(source_event_seq) AND source_state_ver<=VALUES(source_state_ver))"
		query := "INSERT INTO conversation_personal_activity (" + columns + ") VALUES " + values.String() +
			" ON DUPLICATE KEY UPDATE " +
			"has_deletes=IF(" + newer + ",VALUES(has_deletes),has_deletes)," +
			"preview_msg_seq=IF(" + newer + ",VALUES(preview_msg_seq),preview_msg_seq)," +
			"preview_visible_from_seq=IF(" + newer + ",VALUES(preview_visible_from_seq),preview_visible_from_seq)," +
			"preview_srv_ts=IF(" + newer + ",VALUES(preview_srv_ts),preview_srv_ts)," +
			"refreshed_ts=IF(" + newer + ",VALUES(refreshed_ts),refreshed_ts)," +
			"source_state_ver=IF(" + newer + ",VALUES(source_state_ver),source_state_ver)," +
			"source_event_seq=IF(source_epoch=VALUES(source_epoch),GREATEST(source_event_seq,VALUES(source_event_seq)),VALUES(source_event_seq))," +
			"source_epoch=VALUES(source_epoch)"
		if err := r.db.WithContext(ctx).Exec(query, args...).Error; err != nil {
			return fmt.Errorf("upsert personal conversation activity: %w", err)
		}
	}
	return nil
}
