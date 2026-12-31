package query

import (
	"context"
	"fmt"
	"strconv"
	"strings"

	dto "lark/pkg/proto/dto_group"

	"gorm.io/gorm"
)

// GroupMemberSearchQuery reads the group relationship and current public profile in one bounded query.
type GroupMemberSearchQuery interface {
	Search(ctx context.Context, convID uint64, viewerUID uint64, keyword string, limit int) ([]*dto.MemberSearchItem, error)
}

type groupMemberSearchQuery struct{ db *gorm.DB }

func NewGroupMemberSearchQuery(db *gorm.DB) GroupMemberSearchQuery {
	return &groupMemberSearchQuery{db: db}
}

func (q *groupMemberSearchQuery) Search(ctx context.Context, convID uint64, viewerUID uint64, keyword string, limit int) ([]*dto.MemberSearchItem, error) {
	var rows []*dto.MemberSearchItem
	lookup := q.db.WithContext(ctx).
		Table("conversation_member AS m").
		Select("m.member_uid,m.alias,COALESCE(p.nickname,'') AS nickname,COALESCE(p.avatar_small,'') AS avatar_small").
		Joins("LEFT JOIN user_profile AS p ON p.uid=m.member_uid AND p.deleted_ts=0").
		Where("m.conv_id=? AND m.member_status=0 AND m.member_uid<>?", convID, viewerUID)
	keyword = strings.TrimSpace(keyword)
	if keyword != "" {
		uid, _ := strconv.ParseUint(keyword, 10, 64)
		lookup = lookup.Where("(LOCATE(?,m.alias)>0 OR LOCATE(?,p.nickname)>0 OR m.member_uid=?)", keyword, keyword, uid)
	}
	if err := lookup.Order("m.member_uid").Limit(limit).Find(&rows).Error; err != nil {
		return nil, fmt.Errorf("search group members: %w", err)
	}
	return rows, nil
}
