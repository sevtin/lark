package query

import (
	"context"
	"fmt"

	"gorm.io/gorm"
)

// ActivityRow 是 chat 中的消息排序源；两侧均存在才表示该用户已完成惰性回填。
type ActivityRow struct {
	ConvID                 uint64
	PublicID               *uint64
	PersonalID             *uint64
	PublicEpoch            string
	PersonalEpoch          string
	MsgSeq                 uint64
	PublicPreviewSeq       uint64
	PublicVisibleFromSeq   uint64
	PublicPreviewTime      uint64
	PublicRefreshedTs      uint64
	HasDeletes             bool
	PersonalPreviewSeq     uint64
	PersonalVisibleFromSeq uint64
	PersonalPreviewTime    uint64
	PersonalRefreshedTs    uint64
}

type ConversationActivityQuery interface {
	ForUser(ctx context.Context, uid uint64, convIDs []uint64) ([]ActivityRow, error)
	CandidateIDs(ctx context.Context, uid uint64, afterTime uint64) ([]uint64, error)
}

type conversationActivityQuery struct{ db *gorm.DB }

func NewConversationActivityQuery(db *gorm.DB) ConversationActivityQuery {
	return &conversationActivityQuery{db: db}
}

func (q *conversationActivityQuery) ForUser(ctx context.Context, uid uint64, convIDs []uint64) ([]ActivityRow, error) {
	if len(convIDs) == 0 {
		return nil, nil
	}
	var rows []ActivityRow
	err := q.db.WithContext(ctx).Raw(`SELECT a.conv_id,
	  a.conv_id AS public_id,a.source_epoch AS public_epoch,a.msg_seq,
  a.preview_msg_seq AS public_preview_seq,a.preview_visible_from_seq AS public_visible_from_seq,
  a.preview_srv_ts AS public_preview_time,a.refreshed_ts AS public_refreshed_ts,
	  p.conv_id AS personal_id,p.source_epoch AS personal_epoch,p.has_deletes,
  p.preview_msg_seq AS personal_preview_seq,p.preview_visible_from_seq AS personal_visible_from_seq,
  p.preview_srv_ts AS personal_preview_time,p.refreshed_ts AS personal_refreshed_ts
FROM conversation_public_activity a
LEFT JOIN conversation_personal_activity p ON p.uid=? AND p.conv_id=a.conv_id
WHERE a.conv_id IN ?`, uid, convIDs).Scan(&rows).Error
	if err != nil {
		return nil, fmt.Errorf("read conversation activity projection: %w", err)
	}
	return rows, nil
}

// 按公共和个人活动时间索引筛选候选；最终可见性仍由 conversation 校验。
func (q *conversationActivityQuery) CandidateIDs(ctx context.Context, uid uint64, afterTime uint64) ([]uint64, error) {
	var ids []uint64
	err := q.db.WithContext(ctx).Raw(`SELECT DISTINCT candidate.conv_id FROM (
 SELECT a.conv_id FROM conversation_public_activity a
 JOIN user_conversation u ON u.uid=? AND u.conv_id=a.conv_id AND u.member_status=0 AND u.removed_ts=0
 WHERE a.preview_srv_ts>=? AND a.preview_srv_ts>0
 UNION ALL
 SELECT p.conv_id FROM conversation_personal_activity p
 JOIN user_conversation u ON u.uid=p.uid AND u.conv_id=p.conv_id AND u.member_status=0 AND u.removed_ts=0
 WHERE p.uid=? AND p.preview_srv_ts>=? AND p.preview_srv_ts>0
) candidate`, uid, afterTime, uid, afterTime).Scan(&ids).Error
	if err != nil {
		return nil, fmt.Errorf("find conversation activity candidates: %w", err)
	}
	return ids, nil
}
