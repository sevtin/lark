package service

import (
	"context"

	dto "lark/pkg/proto/dto_group"
)

// fillMemberDisplay enriches authorized member rows without caching user profiles.
func (s *groupService) fillMemberDisplay(ctx context.Context, rows []*dto.ConversationMember) error {
	ids := make([]int64, 0, len(rows))
	byUID := make(map[int64]*dto.ConversationMember, len(rows))
	for _, row := range rows {
		if row == nil {
			continue
		}
		row.Nickname = ""
		row.AvatarSmall = ""
		uid := int64(row.MemberUid)
		ids = append(ids, uid)
		byUID[uid] = row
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
