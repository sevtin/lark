package service

import (
	"context"
	"fmt"

	"lark/pkg/constant"
)

// mentionAllAllowed reads the current group policy only for ordinary members.
func (s *groupService) mentionAllAllowed(ctx context.Context, convID uint64, role uint32) (bool, error) {
	if role >= constant.ConversationRoleAdmin {
		return true, nil
	}
	config, err := s.configs.Get(ctx, convID)
	if err != nil {
		return false, fmt.Errorf("query group mention-all policy: %w", err)
	}
	return config.MentionAllPolicy == constant.GroupMentionAllMembers, nil
}
