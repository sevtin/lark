package service

import (
	"context"
	"fmt"
	"log/slog"
	"time"

	"golang.org/x/sync/errgroup"

	"lark/domain/cache"
	"lark/pkg/msgpolicy"
	dto "lark/pkg/proto/dto_msg"
	historypb "lark/pkg/proto/pb_history"
)

type listMessageAccess struct {
	deleted   map[uint64]bool
	audiences map[uint64]*dto.ListAudience
}

func (s *conversationService) listMetadata(ctx context.Context, uid int64, v *conversationSource, before uint64) ([]*dto.ListMessage, listMessageAccess, error) {
	response, err := s.query.History.MessageMetadata(ctx, &historypb.MessageMetadataReq{Uid: uid, ConvId: v.info.ConvId, ConvType: v.info.ConvType, Before: before, Lower: v.historyLower(), High: v.head.MsgSeq})
	if err != nil {
		return nil, listMessageAccess{}, err
	}
	if response == nil || response.Code != 0 || response.Data == nil {
		return nil, listMessageAccess{}, fmt.Errorf("missing message metadata response")
	}
	data := response.Data
	return data.Items, metadataAccess(data), nil
}

func metadataAccess(data *historypb.MessageMetadataData) listMessageAccess {
	access := listMessageAccess{deleted: map[uint64]bool{}, audiences: map[uint64]*dto.ListAudience{}}
	for _, seq := range data.GetDeletedSeqs() {
		access.deleted[seq] = true
	}
	for _, row := range data.GetAudiences() {
		access.audiences[row.MsgSeq] = row
	}
	return access
}

func messageOrigin(m *dto.ListMessage) uint64 {
	return msgpolicy.MessageOrigin(m.MsgSeq, m.MsgType, m.RefSeq)
}
func (a listMessageAccess) visible(m *dto.ListMessage, lower uint64, convType uint32) bool {
	return msgpolicy.CheckHistoryVisibility(m, lower, convType, a.deleted, a.audiences[m.MsgSeq] != nil) == msgpolicy.HistoryVisible
}

// previewPositions只选择历史范围内的摘要候选，缺失或越过提交水位时回扫。
func previewPositions(v *conversationSource) ([]uint64, bool) {
	lower := v.historyLower()
	seqs := make([]uint64, 0, len(v.pointers))
	seen := make(map[uint64]bool, len(v.pointers))
	fallback := len(v.pointers) == 0 && v.head.MsgSeq > lower
	for _, pointer := range v.pointers {
		if pointer.VisibleFromSeq <= lower || seen[pointer.MsgSeq] {
			continue
		}
		if pointer.MsgSeq > v.head.MsgSeq {
			fallback = true
			continue
		}
		seen[pointer.MsgSeq] = true
		seqs = append(seqs, pointer.MsgSeq)
	}
	return seqs, fallback
}

// 摘要候选已经跨会话批量加载；仅不可见或缺失的摘要继续有界回扫。
func (s *conversationService) scanProjection(ctx context.Context, uid int64, v *conversationSource, candidates *historypb.MessageMetadataData) (*cache.ConversationProjection, error) {
	result := &cache.ConversationProjection{Version: v.projectionVersion}
	lower := v.historyLower()
	var origin uint64
	seqs, fallback := previewPositions(v)
	pointers := make(map[uint64]bool, len(seqs))
	for _, seq := range seqs {
		pointers[seq] = true
	}
	if len(seqs) > 0 {
		rows, access := candidates.GetItems(), metadataAccess(candidates)
		visiblePointers := 0
		for _, row := range rows {
			if !access.visible(row, lower, v.info.ConvType) {
				continue
			}
			next := messageOrigin(row)
			if pointers[row.MsgSeq] {
				visiblePointers++
				if next > origin {
					origin = next
					result.LastSeq = row.MsgSeq
					result.LastTime = row.SrvTs
				}
			}
		}
		fallback = fallback || visiblePointers < len(pointers)
	}
	if !fallback {
		return result, nil
	}
	var before uint64
	started := time.Now()
	metadataRows := 0
	for {
		rows, access, err := s.listMetadata(ctx, uid, v, before)
		if err != nil {
			return nil, err
		}
		if len(rows) == 0 {
			break
		}
		metadataRows += len(rows)
		stop := false
		for _, row := range rows {
			before = row.MsgSeq
			if row.MsgSeq <= lower {
				stop = true
				break
			}
			if access.visible(row, lower, v.info.ConvType) {
				if next := messageOrigin(row); next > origin {
					origin = next
					result.LastSeq = row.MsgSeq
					result.LastTime = row.SrvTs
				}
			}
			if origin > 0 && row.MsgSeq < origin {
				stop = true
				break
			}
		}
		if stop || len(rows) < conversationScanBatchSize {
			break
		}
	}
	slog.DebugContext(ctx, "conversation projection metadata scan", "rows", metadataRows,
		"duration", time.Since(started))
	return result, nil
}

// 调用方已读取完整消息源，恢复后按批核对，变化时拒绝发布。
func (s *conversationService) recoverProjections(ctx context.Context, uid int64, views []*conversationSource) (map[uint64]*cache.ConversationProjection, error) {
	ids := sourceIDs(views)

	candidates, err := s.previewMetadata(ctx, uid, views)
	if err != nil {
		return nil, err
	}
	results := make([]*cache.ConversationProjection, len(views))
	jobs, loadCtx := errgroup.WithContext(ctx)
	jobs.SetLimit(conversationPreviewConcurrency)
	for i, v := range views {
		jobs.Go(func() error {
			var err error
			results[i], err = s.scanProjection(loadCtx, uid, v, candidates[v.info.ConvId])
			return err
		})
	}
	if err := jobs.Wait(); err != nil {
		return nil, err
	}
	after, err := s.messageSources(ctx, uid, ids)
	if err != nil {
		return nil, err
	}
	if err := validateMessageSources(views, after); err != nil {
		return nil, err
	}
	out := make(map[uint64]*cache.ConversationProjection, len(views))
	for i, v := range views {
		out[v.info.ConvId] = results[i]
	}
	return out, nil
}

func validateMessageSources(views []*conversationSource, source *messageListSource) error {
	for _, v := range views {
		fresh := *v
		fresh.setMessageState(source)
		version, err := fresh.hashSource(nil)
		if err != nil {
			return err
		}
		expected, err := v.hashSource(nil)
		if err != nil {
			return err
		}
		if version != expected {
			return errListChanged
		}
	}
	return nil
}

const conversationPreviewConcurrency = 8

// 未读不进入预览缓存，始终使用当前批次的计数和历史边界。
func (s *conversationService) resolveProjections(ctx context.Context, uid int64, views []*conversationSource) error {
	active := make([]*conversationSource, 0, len(views))
	for _, v := range views {
		if v != nil {
			active = append(active, v)
		}
	}
	counts, err := s.unreadCounts(ctx, uid, active)
	if err != nil {
		return err
	}
	if err := s.resolvePreviews(ctx, uid, views); err != nil {
		return err
	}
	for _, v := range active {
		v.unread = counts[v.info.ConvId]
	}
	return nil
}

func (s *conversationService) resolvePreviews(ctx context.Context, uid int64, views []*conversationSource) error {
	return s.resolvePreviewsMeasured(ctx, uid, views, nil)
}

func (s *conversationService) resolvePreviewsMeasured(ctx context.Context, uid int64, views []*conversationSource, stats *activityOrderStats) error {
	keys := make([]cache.ConversationProjectionKey, 0, len(views))
	byID := make(map[uint64]*conversationSource, len(views))
	for _, v := range views {
		if v == nil {
			continue
		}
		if v.head.MsgSeq == 0 {
			v.projection = &cache.ConversationProjection{Version: v.projectionVersion}
			continue
		}
		if byID[v.info.ConvId] == nil {
			keys = append(keys, cache.ConversationProjectionKey{ConvID: v.info.ConvId, Version: v.projectionVersion})
			byID[v.info.ConvId] = v
		}
	}
	values, err := s.query.Projections.LoadBatch(ctx, uid, keys, func(loadCtx context.Context, missing []cache.ConversationProjectionKey) (map[uint64]*cache.ConversationProjection, error) {
		targets := make([]*conversationSource, 0, len(missing))
		for _, key := range missing {
			targets = append(targets, byID[key.ConvID])
		}
		projections, err := s.recoverProjections(loadCtx, uid, targets)
		if err == nil && stats != nil {
			stats.recovered += len(targets)
		}
		return projections, err
	})
	if err != nil {
		return err
	}
	for _, v := range views {
		if v != nil && v.head.MsgSeq > 0 {
			v.projection = values[v.info.ConvId]
		}
	}
	return nil
}
func (v *conversationSource) visible() bool {
	return v.settings.DeletedTs == 0 || v.projection.LastSeq > v.settings.HiddenSeq
}
