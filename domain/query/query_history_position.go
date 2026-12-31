package query

import (
	"context"
	"fmt"

	"gorm.io/gorm"

	"lark/pkg/common/xmysql"
)

// HistoryPosition 在同一条 SQL 中读取消息库代次和会话提交水位。
type HistoryPosition struct {
	ConvID   uint64
	Epoch    string
	MsgSeq   uint64
	EventSeq uint64
}

// HistoryListPosition 的个人删除标记只在本次分页中使用，不参与共享窗口版本。
type HistoryListPosition struct {
	HistoryPosition
	HasDeletes bool
}

type HistoryPositionQuery interface {
	ForViewer(ctx context.Context, convID uint64, uid uint64) (HistoryListPosition, error)
	Current(ctx context.Context, convID uint64) (HistoryPosition, error)
}

type historyPositionQuery struct{ db *gorm.DB }

func NewHistoryPositionQuery(db *gorm.DB) HistoryPositionQuery {
	return &historyPositionQuery{db: db}
}

const historyPositionColumns = `SELECT s.epoch, COALESCE(h.msg_seq,0) AS msg_seq, COALESCE(h.event_seq,0) AS event_seq`
const historyPositionTables = `
FROM service_state s
LEFT JOIN message_commit_head h ON h.conv_id=?`

func (q *historyPositionQuery) Current(ctx context.Context, convID uint64) (HistoryPosition, error) {
	// 水位必须与后续候选和可见性查询来自同一已提交数据源。
	const statement = historyPositionColumns + historyPositionTables + " WHERE s.id=1"
	row, err := scanHistoryPosition(xmysql.UsePrimary(q.db).WithContext(ctx).Raw(statement, convID), convID)
	return row.HistoryPosition, err
}

func (q *historyPositionQuery) ForViewer(ctx context.Context, convID uint64, uid uint64) (HistoryListPosition, error) {
	const statement = historyPositionColumns + `, EXISTS (
    SELECT 1 FROM message_user_delete d WHERE d.conv_id=? AND d.uid=?
) AS has_deletes` + historyPositionTables + " WHERE s.id=1"
	return scanHistoryPosition(xmysql.UsePrimary(q.db).WithContext(ctx).Raw(statement, convID, uid, convID), convID)
}

func scanHistoryPosition(result *gorm.DB, convID uint64) (HistoryListPosition, error) {
	// 尚未写入消息的会话没有提交行，仍需返回有效代次。
	var p HistoryListPosition
	if err := result.Scan(&p).Error; err != nil {
		return HistoryListPosition{}, fmt.Errorf("query history position: %w", err)
	}
	if p.Epoch == "" {
		return HistoryListPosition{}, fmt.Errorf("missing message service epoch")
	}
	p.ConvID = convID
	return p, nil
}
