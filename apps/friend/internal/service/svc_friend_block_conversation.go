package service

import (
	"context"
	"errors"
	"fmt"

	"gorm.io/gorm"

	"lark/pkg/constant"
)

// setBlockedConversation 与黑名单写入共用事务，只修改操作者的会话列表投影。
func (s *friendService) setBlockedConversation(ctx context.Context, tx *gorm.DB, uid uint64, target uint64, blocked bool, now uint64) error {
	conversation, err := s.conversations.LockPrivateTx(ctx, tx, min(uid, target), max(uid, target))
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("lock blocked private conversation: %w", err)
	}
	if blocked {
		personal, err := s.personal.GetTx(ctx, tx, uid, conversation.ConvId)
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil
		}
		if err != nil {
			return fmt.Errorf("lock blocked personal conversation: %w", err)
		}
		if personal.RemovedTs != 0 {
			return nil
		}
		if err := s.personal.UpdateTx(ctx, tx, uid, conversation.ConvId, map[string]any{"removed_ts": now, "updated_ts": now}); err != nil {
			return err
		}
		return s.syncPending.EnqueueTx(ctx, tx, uid, conversation.ConvId)
	}
	// 拉黑期间若本人又删除了好友，解除黑名单不能恢复已删除的会话。
	friend, err := s.friends.GetTx(ctx, tx, uid, target)
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("lock unblocked friendship: %w", err)
	}
	if friend.DeletedTs != 0 {
		return nil
	}
	member, err := s.members.LockTx(ctx, tx, conversation.ConvId, uid)
	if err != nil {
		return fmt.Errorf("lock unblocked private member: %w", err)
	}
	if member.MemberStatus != constant.ConversationMemberActive {
		return fmt.Errorf("unblocked private member is inactive")
	}
	return s.restorePrivateProjection(ctx, tx, member, friend.Remark, false, now)
}
