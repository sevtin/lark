package query

import (
	"context"
	"fmt"

	"gorm.io/gorm"

	"lark/pkg/common/xmysql"
	"lark/pkg/constant"
	dto "lark/pkg/proto/dto_msg"
)

// PrivateAccessQuery 读取私聊和当前用户的有效成员信息，授权由 friend 判断。
type PrivateAccessQuery interface {
	Get(ctx context.Context, convID uint64, uid uint64) (*dto.Access, error)
}

type privateAccessQuery struct{ db *gorm.DB }

func NewPrivateAccessQuery(db *gorm.DB) PrivateAccessQuery {
	return &privateAccessQuery{db: db}
}

func (q *privateAccessQuery) Get(ctx context.Context, convID uint64, uid uint64) (*dto.Access, error) {
	// 保留会话行以区分会话不存在与成员失效。未匹配时 MemberUid 为零。
	var data dto.Access
	err := xmysql.UsePrimary(q.db).WithContext(ctx).Table("conversation AS c").
		Select(`c.conv_id,c.conv_type,c.conv_status,c.permissions,c.clear_seq,c.member_ver,
 c.private_uid_low,c.private_uid_high,m.member_uid,m.role,m.admin_rights,
 m.banned_rights,m.banned_until_ts,m.min_visible_seq,m.clear_seq AS member_clear_seq,
 m.alias,m.join_ver`).
		Joins("LEFT JOIN conversation_member AS m ON m.conv_id=c.conv_id AND m.member_uid=? AND m.member_status=?", uid, constant.ConversationMemberActive).
		Where("c.conv_id=? AND c.deleted_ts=0", convID).
		Take(&data).Error
	if err != nil {
		return nil, fmt.Errorf("query private conversation access: %w", err)
	}
	return &data, nil
}
