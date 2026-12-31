package service

import (
	"context"
	"errors"

	"lark/domain/po"

	"gorm.io/gorm"
)

// advanceBlockedContact 在双方列表锁保护下发布通讯录可见性变化，不删除好友关系。
func (s *friendService) advanceBlockedContact(ctx context.Context, tx *gorm.DB, uid uint64, target uint64, now uint64) error {
	row, err := s.friends.GetTx(ctx, tx, uid, target)
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	if row.DeletedTs != 0 {
		return nil
	}
	ver, err := s.states.AdvanceTx(ctx, tx, uid, po.UserListTypeFriend, now)
	if err != nil {
		return err
	}
	return s.friends.UpdateTx(ctx, tx, uid, target, map[string]any{"ver": ver, "updated_ts": now})
}
