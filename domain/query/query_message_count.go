package query

import (
	"context"
	"fmt"
	"strings"

	"gorm.io/gorm"

	"lark/pkg/common/xmysql"
	"lark/pkg/msgpolicy"
	pb "lark/pkg/proto/pb_history"
)

// MessageCountQuery 批量读取存储计数水位，并为部分已读和历史边界换算精确成员基线。
type MessageCountQuery interface {
	Positions(ctx context.Context, uid uint64, convIDs []uint64, versionsOnly bool) (*pb.MessageSourcesData, error)
	Bases(ctx context.Context, uid uint64, bounds []*pb.MessageCountBoundary) ([]int64, error)
	BaseTx(ctx context.Context, tx *gorm.DB, uid uint64, bound *pb.MessageCountBoundary) (int64, error)
}

type messageCountQuery struct{ db *gorm.DB }

func NewMessageCountQuery(db *gorm.DB) MessageCountQuery { return &messageCountQuery{db: db} }

// 部分已读在提交锁内读取，入群和清空在投影前后校验水位。两处复用同一可见性规则。
// 按请求序号还原顺序，重复会话和空区间也各返回一行。操作提示在写入时固定为不计数。
const countAtBoundary = `
SELECT %d AS pos, COUNT(*) AS remaining FROM message m
 WHERE m.conv_id=? AND m.msg_seq>? AND m.msg_seq<=?
 AND m.sender_uid<>? AND m.deleted_ts=0 AND m.status=0
 AND ((m.unread_mode=? AND (m.conv_type=1 OR m.visibility_scope=?))
      OR EXISTS (SELECT 1 FROM message_user_rule a
                 WHERE a.conv_id=m.conv_id AND a.msg_seq=m.msg_seq AND a.uid=?
                 AND (m.unread_mode=? OR (m.unread_mode=? AND a.is_unread_target<>0))))
 AND NOT EXISTS (SELECT 1 FROM message_user_delete d
                 WHERE d.conv_id=m.conv_id AND d.msg_seq=m.msg_seq AND d.uid=?)`

func (q *messageCountQuery) BaseTx(ctx context.Context, tx *gorm.DB, uid uint64, b *pb.MessageCountBoundary) (int64, error) {
	if tx == nil {
		return 0, xmysql.ErrNoTransaction
	}
	bases, err := readCountBases(ctx, tx, uid, []*pb.MessageCountBoundary{b})
	if err != nil {
		return 0, err
	}
	return bases[0], nil
}

func (q *messageCountQuery) Bases(ctx context.Context, uid uint64, bounds []*pb.MessageCountBoundary) ([]int64, error) {
	return readCountBases(ctx, xmysql.UsePrimary(q.db), uid, bounds)
}

func readCountBases(ctx context.Context, db *gorm.DB, uid uint64, bounds []*pb.MessageCountBoundary) ([]int64, error) {
	if len(bounds) == 0 {
		return nil, nil
	}
	// 每个分支单独绑定联合主键范围，避免关联子查询只按 conv_id 定位。
	var statement strings.Builder
	statement.Grow(len(countAtBoundary) * len(bounds))
	var args []any
	for i, b := range bounds {
		if i > 0 {
			statement.WriteString(" UNION ALL ")
		}
		// 仅拼接内部序号，所有业务参数均绑定到占位符。
		fmt.Fprintf(&statement, countAtBoundary, i)
		args = append(args, b.ConvId, b.Lower, b.High, uid,
			msgpolicy.UnreadAllVisible, msgpolicy.VisibilityAllMembers,
			uid, msgpolicy.UnreadAllVisible, msgpolicy.UnreadSelectedVisible, uid)
	}
	var rows []struct {
		Pos       int
		Remaining int64
	}
	if err := db.WithContext(ctx).Raw(statement.String(), args...).Scan(&rows).Error; err != nil {
		return nil, fmt.Errorf("read member count positions: %w", err)
	}
	if len(rows) != len(bounds) {
		return nil, fmt.Errorf("incomplete member count positions")
	}
	bases := make([]int64, len(bounds))
	for _, row := range rows {
		bases[row.Pos] = bounds[row.Pos].TotalMsgCount - row.Remaining
	}
	return bases, nil
}
