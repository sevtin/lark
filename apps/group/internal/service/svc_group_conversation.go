package service

import (
	"context"
	"gorm.io/gorm"
)

func (s *groupService) updateConversation(ctx context.Context, tx *gorm.DB, convID uint64, values map[string]any) error {
	if err := s.conversations.UpdateTx(ctx, tx, convID, values); err != nil {
		return err
	}
	return s.syncPending.EnqueueTx(ctx, tx, 0, convID)
}
