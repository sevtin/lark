package service

import (
	"context"
	"errors"

	"lark/domain/po"
	"lark/pkg/common/xsnowflake"
	dto "lark/pkg/proto/dto_friend"

	"gorm.io/gorm"
)

// Pair operations lock the two state rows in UID order before any relationship rows.
func (s *friendService) lockPair(ctx context.Context, tx *gorm.DB, uid uint64, target uint64, now uint64) error {
	low, high := min(uid, target), max(uid, target)
	if _, err := s.conversations.LockPrivateTx(ctx, tx, low, high); err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
		return err
	}
	if _, err := s.states.LockTx(ctx, tx, low, po.UserListTypeFriend, now); err != nil {
		return err
	}
	_, err := s.states.LockTx(ctx, tx, high, po.UserListTypeFriend, now)
	return err
}

// pairBlocks 在双方列表锁下分别返回两个方向的有效黑名单。
func (s *friendService) pairBlocks(ctx context.Context, tx *gorm.DB, uid uint64, target uint64) (bool, bool, error) {
	var blocked [2]bool
	for index, pair := range [][2]uint64{{uid, target}, {target, uid}} {
		row, err := s.blocks.GetTx(ctx, tx, pair[0], pair[1])
		if errors.Is(err, gorm.ErrRecordNotFound) {
			continue
		}
		if err != nil {
			return false, false, err
		}
		blocked[index] = row.DeletedTs == 0
	}
	return blocked[0], blocked[1], nil
}

// establishFriendship 恢复关系与备注并分配列表版本，返回提交后发送提示所需的会话ID和成员版本。
func (s *friendService) establishFriendship(ctx context.Context, tx *gorm.DB, uid uint64, target uint64, source uint32, now uint64) (uint64, uint64, error) {
	private, err := s.conversations.LockPrivateTx(ctx, tx, min(uid, target), max(uid, target))
	if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
		return 0, 0, err
	}
	convID := uint64(0)
	memberVer := uint64(1)
	if private != nil {
		convID = private.ConvId
		memberVer = private.MemberVer
	}
	changed := false
	for _, pair := range [][2]uint64{{min(uid, target), max(uid, target)}, {max(uid, target), min(uid, target)}} {
		row, err := s.friends.GetTx(ctx, tx, pair[0], pair[1])
		if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
			return 0, 0, err
		}
		if err == nil && row.DeletedTs == 0 {
			continue
		}
		changed = true
		ver, err := s.states.AdvanceTx(ctx, tx, pair[0], po.UserListTypeFriend, now)
		if err != nil {
			return 0, 0, err
		}
		if row == nil {
			err = s.friends.CreateTx(ctx, tx, &po.Friend{
				RelationId: uint64(xsnowflake.NewSnowflakeID()),
				Uid:        pair[0],
				FriendUid:  pair[1],
				ConvId:     convID,
				Source:     source,
				Ver:        ver,
				CreatedTs:  now,
				UpdatedTs:  now,
			})
		} else {
			err = s.friends.UpdateTx(ctx, tx, pair[0], pair[1], map[string]any{"conv_id": convID, "deleted_ts": 0, "ver": ver, "source": source, "updated_ts": now})
		}
		if err != nil {
			return 0, 0, err
		}
	}
	if !changed {
		return 0, 0, nil
	}
	friends := make([]*dto.Friend, 0, 2)
	for _, pair := range [][2]uint64{{min(uid, target), max(uid, target)}, {max(uid, target), min(uid, target)}} {
		row, err := s.friends.GetTx(ctx, tx, pair[0], pair[1])
		if err != nil {
			return 0, 0, err
		}
		friends = append(friends, row)
	}
	id, err := s.ensurePrivateConversation(ctx, tx, uid, target, friends, now, true)
	if err != nil {
		return 0, 0, err
	}
	return id, memberVer, nil
}
