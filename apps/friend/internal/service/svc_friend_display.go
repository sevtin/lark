package service

import (
	"context"
	"lark/pkg/proto/dto_friend"
)

// fillDisplay 查询本页有效关系的最小公开资料，避免逐好友 RPC 和长事务。
func (s *friendService) fillDisplay(ctx context.Context, rows []*dto_friend.Friend) error {
	ids := make([]int64, 0, len(rows))
	byUID := make(map[int64]*dto_friend.Friend, len(rows))
	for _, row := range rows {
		if row.DeletedTs != 0 || row.Blocked {
			continue
		}
		id := int64(row.FriendUid)
		ids = append(ids, id)
		byUID[id] = row
	}
	if len(ids) == 0 {
		return nil
	}
	profiles, err := s.profiles.FindDisplay(ctx, ids)
	if err != nil {
		return err
	}
	for _, profile := range profiles {
		if row := byUID[profile.Uid]; row != nil {
			row.Nickname = profile.Nickname
			row.AvatarSmall = profile.AvatarSmall
		}
	}
	return nil
}
