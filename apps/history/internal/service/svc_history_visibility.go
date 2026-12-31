package service

import (
	"context"
	"fmt"

	"golang.org/x/sync/errgroup"

	"lark/pkg/msgpolicy"
	dto "lark/pkg/proto/dto_msg"
	msg "lark/pkg/proto/pb_msg"
)

// isVisible 实时检查个人删除；仅群聊检查消息白名单，缓存只用于正文。
func (s *historyService) isVisible(ctx context.Context, a *dto.Access, uid uint64, m *msg.Message) (bool, error) {
	if m == nil {
		return false, nil
	}
	lower := msgpolicy.AccessHistoryLower(a)
	origin := msgpolicy.MessageOrigin(m.MsgSeq, uint32(m.MsgType), m.RefSeq)
	if !msgpolicy.InHistoryRange(m.MsgSeq, origin, lower, uint32(m.Status)) {
		return false, nil
	}
	hidden, err := s.dependencies.Deletes.Exists(ctx, m.ConvId, m.MsgSeq, uid)
	if err != nil || hidden {
		return false, err
	}
	if origin != m.MsgSeq {
		hidden, err := s.dependencies.Deletes.Exists(ctx, m.ConvId, origin, uid)
		if err != nil || hidden {
			return false, err
		}
	}
	if msgpolicy.RequiresAudience(a.ConvType, m.VisibilityScope) {
		return s.dependencies.Rules.Exists(ctx, m.ConvId, m.MsgSeq, uid)
	}
	return true, nil
}

func (s *historyService) batchVisibility(ctx context.Context, uid uint64, convID uint64, convType uint32, lower uint64, hasDeletes bool, rows []*dto.ListMessage) ([]msgpolicy.HistoryVisibility, error) {
	visibility := make([]msgpolicy.HistoryVisibility, len(rows))
	var seqs, rules []uint64
	if hasDeletes {
		seqs = make([]uint64, 0, len(rows)*2)
	}
	for i, row := range rows {
		if row.ConvId != convID {
			return nil, fmt.Errorf("history metadata does not match conversation")
		}
		// 先按历史边界和状态过滤。没有删除和名单查询时，本次判定即为最终结果。
		visibility[i] = msgpolicy.CheckHistoryVisibility(row, lower, convType, nil, false)
		if visibility[i] == msgpolicy.HistoryOutsideRange {
			continue
		}
		if hasDeletes {
			seqs = append(seqs, row.MsgSeq)
			if origin := msgpolicy.MessageOrigin(row.MsgSeq, row.MsgType, row.RefSeq); origin != row.MsgSeq {
				seqs = append(seqs, origin)
			}
		}
		if visibility[i] == msgpolicy.HistoryOutsideAudience {
			rules = append(rules, row.MsgSeq)
		}
	}
	if len(seqs) == 0 && len(rules) == 0 {
		return visibility, nil
	}
	var deleted []uint64
	var audience []*dto.ListAudience
	if len(seqs) == 0 {
		var err error
		audience, err = s.dependencies.Rules.FindAudience(ctx, convID, uid, rules)
		if err != nil {
			return nil, err
		}
	} else if len(rules) == 0 {
		var err error
		deleted, err = s.dependencies.Deletes.FindDeleted(ctx, convID, uid, seqs)
		if err != nil {
			return nil, err
		}
	} else {
		jobs, loadCtx := errgroup.WithContext(ctx)
		jobs.Go(func() error {
			var err error
			deleted, err = s.dependencies.Deletes.FindDeleted(loadCtx, convID, uid, seqs)
			return err
		})
		jobs.Go(func() error {
			var err error
			audience, err = s.dependencies.Rules.FindAudience(loadCtx, convID, uid, rules)
			return err
		})
		if err := jobs.Wait(); err != nil {
			return nil, err
		}
	}
	hidden := make(map[uint64]bool, len(deleted))
	allowed := make(map[uint64]bool, len(audience))
	for _, seq := range deleted {
		hidden[seq] = true
	}
	for _, row := range audience {
		allowed[row.MsgSeq] = true
	}
	for i, row := range rows {
		visibility[i] = msgpolicy.CheckHistoryVisibility(row, lower, convType, hidden, allowed[row.MsgSeq])
	}
	return visibility, nil
}
