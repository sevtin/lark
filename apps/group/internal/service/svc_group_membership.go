package service

import (
	"context"
	"errors"
	"fmt"

	"gorm.io/gorm"

	"lark/domain/po"
	"lark/pkg/constant"
	dto "lark/pkg/proto/dto_group"
	historypb "lark/pkg/proto/pb_history"
)

func (s *groupService) joinMember(ctx context.Context, tx *gorm.DB, conv *dto.Conversation, uid uint64, inviter uint64, source uint32, cfg *dto.GroupConfig, now uint64) error {
	member, err := s.members.GetTx(ctx, tx, conv.ConvId, uid)
	if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
		return err
	}
	if member != nil && member.MemberStatus == constant.ConversationMemberActive {
		return nil
	}
	if member != nil && member.MemberStatus == constant.ConversationMemberBanned {
		return fmt.Errorf("member is banned from joining")
	}
	if conv.MemberCount >= cfg.MemberLimit {
		return fmt.Errorf("member limit exceeded")
	}
	minSeq := uint64(0)
	if cfg.HistoryVisible == 0 {
		response, err := s.history.MessageHead(ctx, &historypb.MessageHeadReq{ConvId: conv.ConvId})
		if err != nil {
			return err
		}
		if response == nil || response.Code != 0 || response.Data == nil {
			return fmt.Errorf("missing committed message head response")
		}
		minSeq = response.Data.MsgSeq + 1
	}
	// Rejoining never restores access to a range hidden on the previous membership.
	if member != nil {
		minSeq = max(minSeq, member.MinVisibleSeq)
	}
	conv.MemberVer++
	conv.MemberCount++
	if member == nil {
		member = &dto.ConversationMember{ConvId: conv.ConvId, MemberUid: uid, MinVisibleSeq: minSeq, MemberVer: conv.MemberVer}
		err = s.members.CreateTx(ctx, tx, &po.ConversationMember{
			ConvId:        conv.ConvId,
			MemberUid:     uid,
			JoinSource:    source,
			InviterUid:    inviter,
			JoinVer:       conv.MemberVer,
			JoinedTs:      now,
			MinVisibleSeq: minSeq,
			MemberVer:     conv.MemberVer,
			CreatedTs:     now,
			UpdatedTs:     now,
		})
	} else {
		member.MemberStatus = 0
		member.Role = 0
		member.MinVisibleSeq = minSeq
		member.MemberVer = conv.MemberVer
		err = s.members.UpdateTx(ctx, tx, conv.ConvId, uid, map[string]any{
			"member_status":   constant.ConversationMemberActive,
			"role":            constant.ConversationRoleMember,
			"admin_rights":    0,
			"banned_rights":   0,
			"banned_until_ts": 0,
			"left_ts":         0,
			"joined_ts":       now,
			"join_ver":        conv.MemberVer,
			"join_source":     source,
			"inviter_uid":     inviter,
			"min_visible_seq": minSeq,
			"member_ver":      conv.MemberVer,
			"updated_ts":      now,
		})
	}
	if err != nil {
		return err
	}
	if err := s.projectMember(ctx, tx, conv.ConvId, member, now); err != nil {
		return err
	}
	return s.updateConversation(ctx, tx, conv.ConvId, map[string]any{"member_count": conv.MemberCount, "member_ver": conv.MemberVer, "updated_ts": now})
}
func (s *groupService) leaveMember(ctx context.Context, tx *gorm.DB, conv *dto.Conversation, member *dto.ConversationMember, memberStatus uint32, now uint64) error {
	conv.MemberVer++
	conv.MemberCount--
	member.MemberStatus = memberStatus
	member.MemberVer = conv.MemberVer
	if err := s.members.UpdateTx(ctx, tx, conv.ConvId, member.MemberUid, map[string]any{"member_status": memberStatus, "left_ts": now, "member_ver": conv.MemberVer, "updated_ts": now}); err != nil {
		return err
	}
	if err := s.projectMember(ctx, tx, conv.ConvId, member, now); err != nil {
		return err
	}
	return s.updateConversation(ctx, tx, conv.ConvId, map[string]any{"member_count": conv.MemberCount, "member_ver": conv.MemberVer, "updated_ts": now})
}
