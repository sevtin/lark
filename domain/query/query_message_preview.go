package query

import (
	"context"
	"fmt"

	"gorm.io/gorm"

	"lark/pkg/common/xmysql"
	dto "lark/pkg/proto/dto_msg"
)

// MessagePreviewQuery 只读取已选中的摘要候选及当前用户的可见性事实。
type MessagePreviewQuery interface {
	Candidates(ctx context.Context, uid uint64, positions []*dto.MessagePosition) ([]*PreviewCandidate, error)
}

type PreviewCandidate struct {
	Message    dto.ListMessage `gorm:"embedded"`
	Deleted    bool
	RefDeleted bool
	// nil 表示不在名单，零表示在名单但不是未读目标。
	UnreadTarget *uint32
}

type messagePreviewQuery struct{ db *gorm.DB }

func NewMessagePreviewQuery(db *gorm.DB) MessagePreviewQuery {
	return &messagePreviewQuery{db: db}
}

func (q *messagePreviewQuery) Candidates(ctx context.Context, uid uint64, positions []*dto.MessagePosition) ([]*PreviewCandidate, error) {
	if len(positions) == 0 {
		return nil, nil
	}
	pairs := make([][]any, 0, len(positions))
	for _, p := range positions {
		pairs = append(pairs, []any{p.ConvId, p.MsgSeq})
	}
	var rows []*PreviewCandidate
	err := xmysql.UsePrimary(q.db).WithContext(ctx).Table("message AS m").
		Select(`m.conv_id,m.msg_seq,m.sender_uid,m.visibility_scope,m.unread_mode,m.status,
 m.srv_ts,m.msg_type,m.ref_seq,m.change_seq,
 d.uid IS NOT NULL AS deleted, ref.uid IS NOT NULL AS ref_deleted,
 a.is_unread_target AS unread_target`).
		Joins("LEFT JOIN message_user_delete d ON d.conv_id=m.conv_id AND d.msg_seq=m.msg_seq AND d.uid=?", uid).
		Joins("LEFT JOIN message_user_delete ref ON m.ref_seq>0 AND ref.conv_id=m.conv_id AND ref.msg_seq=m.ref_seq AND ref.uid=?", uid).
		Joins("LEFT JOIN message_user_rule a ON a.conv_id=m.conv_id AND a.msg_seq=m.msg_seq AND a.uid=?", uid).
		Where("(m.conv_id,m.msg_seq) IN ? AND m.deleted_ts=0", pairs).Find(&rows).Error
	if err != nil {
		return nil, fmt.Errorf("read preview candidates and personal visibility: %w", err)
	}
	return rows, nil
}
