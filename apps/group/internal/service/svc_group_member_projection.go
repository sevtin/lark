package service

import (
	"context"
	"errors"
	"fmt"
	"sort"

	"gorm.io/gorm"

	"lark/domain/po"
	"lark/pkg/constant"
	dto "lark/pkg/proto/dto_group"
)

func sortedUIDs(uids []uint64) []uint64 {
	rows := append([]uint64(nil), uids...)
	sort.Slice(rows, func(i, j int) bool { return rows[i] < rows[j] })
	return rows
}
func (s *groupService) lockUsers(ctx context.Context, tx *gorm.DB, uids []uint64, now uint64) error {
	for _, uid := range sortedUIDs(uids) {
		if _, err := s.states.LockTx(ctx, tx, uid, po.UserListTypeGroup, now); err != nil {
			return err
		}
	}
	return nil
}

// Called under the conversation lock and all affected user state locks.
func (s *groupService) projectMember(ctx context.Context, tx *gorm.DB, convID uint64, member *dto.ConversationMember, now uint64) error {
	ver, err := s.states.AdvanceTx(ctx, tx, member.MemberUid, po.UserListTypeGroup, now)
	if err != nil {
		return err
	}
	row, err := s.personal.GetTx(ctx, tx, member.MemberUid, convID)
	if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
		return err
	}
	removed := uint64(0)
	if member.MemberStatus != constant.ConversationMemberActive {
		removed = now
	}
	if row == nil {
		err = s.personal.CreateTx(ctx, tx, &po.UserConversation{
			Uid:           member.MemberUid,
			ConvId:        convID,
			ConvType:      constant.ConversationTypeGroup,
			GroupVer:      ver,
			RemovedTs:     removed,
			MemberStatus:  member.MemberStatus,
			Role:          member.Role,
			MinVisibleSeq: member.MinVisibleSeq,
			ClearSeq:      member.ClearSeq,
			StateVer:      1,
			CreatedTs:     now,
			UpdatedTs:     now,
		})
	} else {
		err = s.personal.UpdateTx(ctx, tx, member.MemberUid, convID, map[string]any{
			"conv_type":       2,
			"group_ver":       ver,
			"removed_ts":      removed,
			"member_status":   member.MemberStatus,
			"role":            member.Role,
			"min_visible_seq": member.MinVisibleSeq,
			"clear_seq":       member.ClearSeq,
			"updated_ts":      now,
		})
	}
	if err != nil {
		return err
	}
	return s.syncPending.EnqueueTx(ctx, tx, member.MemberUid, convID)
}

// Member rows, personal projections, versions and pending changes share one transaction.
func (s *groupService) writeMembers(ctx context.Context, tx *gorm.DB, convID uint64, members []*po.ConversationMember, now uint64) error {
	uids := make([]uint64, len(members))
	for i, member := range members {
		uids[i] = member.MemberUid
	}
	versions, err := s.states.AdvanceManyTx(ctx, tx, uids, po.UserListTypeGroup, now)
	if err != nil {
		return fmt.Errorf("advance member lists: %w", err)
	}
	personal := make([]*po.UserConversation, 0, len(members))
	for _, member := range members {
		personal = append(personal, &po.UserConversation{
			Uid:           member.MemberUid,
			ConvId:        convID,
			ConvType:      constant.ConversationTypeGroup,
			GroupVer:      versions[member.MemberUid],
			Role:          member.Role,
			MinVisibleSeq: member.MinVisibleSeq,
			ClearSeq:      member.ClearSeq,
			StateVer:      1,
			CreatedTs:     now,
			UpdatedTs:     now,
		})
	}
	if err := s.members.UpsertManyTx(ctx, tx, members); err != nil {
		return fmt.Errorf("write batch members: %w", err)
	}
	if err := s.personal.UpsertManyTx(ctx, tx, personal); err != nil {
		return fmt.Errorf("write batch member projections: %w", err)
	}
	return s.syncPending.EnqueueManyTx(ctx, tx, uids, convID)
}
