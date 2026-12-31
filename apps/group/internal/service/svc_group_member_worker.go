package service

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"time"

	"github.com/IBM/sarama"
	"github.com/bytedance/sonic"
	"gorm.io/gorm"

	"lark/domain/po"
	"lark/pkg/common/xlog"
	"lark/pkg/common/xmysql"
	"lark/pkg/constant"
	dto "lark/pkg/proto/dto_group"
	historypb "lark/pkg/proto/pb_history"
	pb "lark/pkg/proto/pb_msg"
)

const (
	// memberBatchWorkTimeout 是消费一个成员批次时执行业务事务的超时。
	memberBatchWorkTimeout = 20 * time.Second
	// memberBatchFailureTimeout 是成员批次出错后记录失败状态的超时。
	memberBatchFailureTimeout = 3 * time.Second
)

func (s *groupService) consumeMemberBatch(ctx context.Context, _ string, message *sarama.ConsumerMessage) error {
	batchID, err := strconv.ParseUint(string(message.Value), 10, 64)
	if err != nil || batchID == 0 {
		xlog.Errorf("invalid group member batch ID")
		return nil
	}
	ticket, err := s.cache.Invalidate(ctx, "group")
	if err != nil {
		s.failMemberBatch(ctx, batchID, fmt.Errorf("invalidate member batch cache: %w", err))
		return nil
	}
	defer s.scheduleCacheDelete(ticket)
	workCtx, cancel := context.WithTimeout(ctx, memberBatchWorkTimeout)
	defer cancel()
	if err = s.applyMemberBatch(workCtx, batchID); err == nil {
		return nil
	}
	s.failMemberBatch(ctx, batchID, err)
	return nil
}

// Business processing errors are acknowledged to Kafka. Recording their outcome
// is best effort and bounded; its failure must not turn into a Kafka callback error.
func (s *groupService) failMemberBatch(ctx context.Context, batchID uint64, cause error) {
	xlog.Errorf("apply group member batch %d: %v", batchID, cause)
	failCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), memberBatchFailureTimeout)
	defer cancel()
	if err := s.memberBatches.Fail(failCtx, batchID, uint64(s.nowMillis())); err != nil {
		xlog.Errorf("record group member batch %d failure: %v", batchID, err)
	}
}

func (s *groupService) applyMemberBatch(ctx context.Context, batchID uint64) error {
	tx, err := xmysql.BeginTx(ctx, s.db)
	if err != nil {
		return fmt.Errorf("begin group member batch: %w", err)
	}
	defer xmysql.Rollback(tx)
	batch, err := s.memberBatches.LockTx(ctx, tx, batchID)
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	if batch.Status != po.GroupMemberBatchPending {
		return nil
	}
	var uids []uint64
	if err = sonic.UnmarshalString(batch.MemberUids, &uids); err != nil {
		return fmt.Errorf("decode group member batch: %w", err)
	}
	conv, err := s.conversations.LockTx(ctx, tx, batch.ConvId)
	if err != nil {
		return err
	}
	if conv.ConvType != constant.ConversationTypeGroup || conv.ConvStatus != constant.ConversationStatusActive {
		return fmt.Errorf("group is closed")
	}
	actor, err := s.members.GetTx(ctx, tx, batch.ConvId, batch.OperatorUid)
	if err != nil {
		return err
	}
	if actor.MemberStatus != constant.ConversationMemberActive || batch.Operation == po.GroupMemberBatchInitialInvite && actor.Role != constant.ConversationRoleOwner {
		return fmt.Errorf("member task operator is no longer eligible")
	}
	cfg, err := s.configs.GetTx(ctx, tx, batch.ConvId)
	if err != nil {
		return err
	}
	if batch.Operation == po.GroupMemberBatchAdditionalInvite && !canInviteMembers(actor, conv, cfg, uint64(s.nowMillis())) {
		return fmt.Errorf("operator no longer has invitation permission")
	}
	// The read view was initialized by the actor lookup after the group lock.
	// Keep account queries after this read and query only targets that still need joining.
	existing, err := s.members.FindStatusesTx(ctx, tx, batch.ConvId, uids)
	if err != nil {
		return err
	}
	states := make(map[uint64]*dto.ConversationMember, len(existing))
	for _, member := range existing {
		states[member.MemberUid] = member
	}
	pending := make([]uint64, 0, len(uids))
	skipped := make([]uint64, 0)
	for _, uid := range uids {
		member := states[uid]
		if member == nil {
			pending = append(pending, uid)
			continue
		}
		if member.MemberStatus == constant.ConversationMemberActive {
			continue
		}
		if member.MemberStatus == constant.ConversationMemberBanned || member.MemberVer > batch.BaseMemberVer {
			skipped = append(skipped, uid)
			continue
		}
		pending = append(pending, uid)
	}
	if len(pending) > 0 {
		exist, err := s.usersExist(ctx, pending)
		if err != nil {
			return err
		}
		if !exist {
			return fmt.Errorf("group member batch contains missing users")
		}
	}
	if conv.MemberCount+uint32(len(pending)) > cfg.MemberLimit {
		return fmt.Errorf("group member limit exceeded")
	}
	now := uint64(s.nowMillis())
	if len(pending) > 0 {
		minSeq := uint64(0)
		if cfg.HistoryVisible == 0 {
			head, err := s.history.MessageHead(ctx, &historypb.MessageHeadReq{ConvId: batch.ConvId})
			if err != nil {
				return err
			}
			if head == nil || head.Code != 0 || head.Data == nil {
				return fmt.Errorf("missing committed group message head")
			}
			minSeq = head.Data.MsgSeq + 1
		}
		// Reuse the batch writer with the live version and visibility boundary.
		if err = s.addBatchMembers(ctx, tx, conv, pending, states, batch.OperatorUid, now, minSeq); err != nil {
			return err
		}
	}
	var failedUids *string
	if len(skipped) > 0 {
		encoded, err := sonic.MarshalString(skipped)
		if err != nil {
			return fmt.Errorf("encode skipped group members: %w", err)
		}
		failedUids = &encoded
	}
	if err = s.memberBatches.CompleteTx(ctx, tx, batchID, failedUids, now); err != nil {
		return err
	}
	if err = xmysql.Commit(tx); err != nil {
		return fmt.Errorf("commit group member batch: %w", err)
	}
	if len(pending) > 0 {
		s.relationTips.Send(ctx, conv.ConvId, conv.ConvType, conv.MemberVer+1, pb.MsgOperation_MSG_OPERATION_GROUP_MEMBER_INVITED, batch.OperatorUid, pending, now)
	}
	return nil
}

func (s *groupService) addBatchMembers(ctx context.Context, tx *gorm.DB, conv *dto.Conversation, uids []uint64, previous map[uint64]*dto.ConversationMember, operator uint64, now uint64, minSeq uint64) error {
	nextVer := conv.MemberVer + 1
	members := make([]*po.ConversationMember, 0, len(uids))
	for _, uid := range uids {
		boundary, clear := minSeq, uint64(0)
		if old := previous[uid]; old != nil {
			boundary = max(boundary, old.MinVisibleSeq)
			clear = old.ClearSeq
		}
		members = append(members, &po.ConversationMember{
			ConvId:        conv.ConvId,
			MemberUid:     uid,
			JoinVer:       nextVer,
			JoinedTs:      now,
			JoinSource:    1,
			InviterUid:    operator,
			MemberVer:     nextVer,
			MinVisibleSeq: boundary,
			ClearSeq:      clear,
			CreatedTs:     now,
			UpdatedTs:     now,
		})
	}
	if err := s.writeMembers(ctx, tx, conv.ConvId, members, now); err != nil {
		return err
	}
	if err := s.updateConversation(ctx, tx, conv.ConvId, map[string]any{"member_count": conv.MemberCount + uint32(len(uids)), "member_ver": nextVer, "updated_ts": now}); err != nil {
		return err
	}
	return nil
}
