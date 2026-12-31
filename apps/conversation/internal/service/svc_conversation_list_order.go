package service

import (
	"context"
	"errors"
	"sort"
	"time"

	"lark/domain/cache"
)

type conversationOrderEntry struct {
	id       uint64
	lastTime uint64
}

type activityOrderStats struct {
	candidates  int
	batches     int
	attempts    int
	exceptional int
	recovered   int
	sortTime    time.Duration
}

// Only keep sort keys across batches. Personal deletions and missing summaries
// can require exact preview recovery, which runs while the batch is in scope.
func (s *conversationService) listOrder(ctx context.Context, uid int64) ([]uint64, error) {
	order, err := s.listOrderEntries(ctx, uid)
	if err != nil {
		return nil, err
	}
	ids := make([]uint64, len(order))
	for i, entry := range order {
		ids[i] = entry.id
	}
	return ids, nil
}

func (s *conversationService) listOrderEntries(ctx context.Context, uid int64) ([]conversationOrderEntry, error) {
	var order []conversationOrderEntry
	err := s.walkListSources(ctx, uid, true, func(sources []*conversationSource) error {
		entries, err := s.orderEntriesFromSources(ctx, uid, sources)
		if err != nil {
			return err
		}
		order = append(order, entries...)
		return nil
	})
	if err != nil {
		return nil, err
	}
	sortOrderEntries(order)
	return order, nil
}

func (s *conversationService) activityOrderEntries(ctx context.Context, uid int64, afterTime uint64) ([]conversationOrderEntry, error) {
	return s.activityOrderEntriesMeasured(ctx, uid, afterTime, nil)
}

func (s *conversationService) activityOrderEntriesMeasured(ctx context.Context, uid int64, afterTime uint64, stats *activityOrderStats) ([]conversationOrderEntry, error) {
	if s.query.Activity == nil {
		return s.listOrderEntries(ctx, uid)
	}
	if stats == nil {
		stats = &activityOrderStats{}
	}
	ids, err := s.query.Activity.CandidateIDs(ctx, uint64(uid), afterTime)
	if err != nil {
		return nil, err
	}
	stats.candidates = len(ids)
	order := make([]conversationOrderEntry, 0, len(ids))
	for start := 0; start < len(ids); start += conversationScanBatchSize {
		stats.batches++
		batch := ids[start:min(start+conversationScanBatchSize, len(ids))]
		var entries []conversationOrderEntry
		var exceptional int
		for attempt := range listReadAttempts {
			stats.attempts++
			if err := waitListReadRetry(ctx, attempt); err != nil {
				return nil, err
			}
			views, err := s.orderSources(ctx, uid, batch)
			if err != nil {
				return nil, err
			}
			entries, exceptional, err = s.orderEntriesFromSourcesMeasured(ctx, uid, views, stats)
			if !errors.Is(err, errListChanged) {
				break
			}
		}
		if err != nil {
			return nil, err
		}
		stats.exceptional += exceptional
		order = append(order, entries...)
	}
	sortStarted := time.Now()
	sortOrderEntries(order)
	stats.sortTime = time.Since(sortStarted)
	return order, nil
}

func (s *conversationService) orderEntriesFromSources(ctx context.Context, uid int64, sources []*conversationSource) ([]conversationOrderEntry, error) {
	order, _, err := s.orderEntriesFromSourcesMeasured(ctx, uid, sources, nil)
	return order, err
}

func (s *conversationService) orderEntriesFromSourcesMeasured(ctx context.Context, uid int64, sources []*conversationSource, stats *activityOrderStats) ([]conversationOrderEntry, int, error) {
	order := make([]conversationOrderEntry, 0, len(sources))
	exceptional := make([]*conversationSource, 0)
	for _, v := range sources {
		if v == nil {
			continue
		}
		v.projection = &cache.ConversationProjection{}
		lower := v.historyLower()
		if v.head.MsgSeq <= lower || v.settings.DeletedTs > 0 && v.head.MsgSeq <= v.settings.HiddenSeq {
			continue
		}
		var origin uint64
		missing := len(v.pointers) == 0
		for _, pointer := range v.pointers {
			if pointer.VisibleFromSeq <= lower {
				continue
			}
			if pointer.MsgSeq > v.head.MsgSeq {
				missing = true
				continue
			}
			if pointer.VisibleFromSeq > origin {
				origin = pointer.VisibleFromSeq
				v.projection.LastSeq = pointer.MsgSeq
				v.projection.LastTime = pointer.SrvTs
			}
		}
		if missing || origin > 0 && v.read.HasDeletes {
			exceptional = append(exceptional, v)
		}
	}
	if err := s.resolveOrderPreviewsMeasured(ctx, uid, exceptional, stats); err != nil {
		return nil, 0, err
	}
	for _, v := range sources {
		if v != nil && v.visible() {
			order = append(order, conversationOrderEntry{id: v.info.ConvId, lastTime: v.projection.LastTime})
		}
	}
	return order, len(exceptional), nil
}

func sortOrderEntries(order []conversationOrderEntry) {
	sort.Slice(order, func(i, j int) bool {
		a, b := order[i], order[j]
		if a.lastTime != b.lastTime {
			return a.lastTime < b.lastTime
		}
		return a.id < b.id
	})
}

// 排序和详情共用预览缓存，未读独立计算。
func (s *conversationService) resolveOrderPreviews(ctx context.Context, uid int64, views []*conversationSource) error {
	return s.resolveOrderPreviewsMeasured(ctx, uid, views, nil)
}

func (s *conversationService) resolveOrderPreviewsMeasured(ctx context.Context, uid int64, views []*conversationSource, stats *activityOrderStats) error {
	if len(views) == 0 {
		return nil
	}
	// 个人删除和缺失摘要须按消息库当前源恢复，不使用可能滞后的 chat 指针。
	if s.query.Activity != nil {
		current, err := s.messageSources(ctx, uid, sourceIDs(views))
		if err != nil {
			return err
		}
		for _, v := range views {
			v.setMessageState(current)
		}
	}
	for _, v := range views {
		version, err := v.projectionFingerprint()
		if err != nil {
			return err
		}
		v.projectionVersion = version
	}
	return s.resolvePreviewsMeasured(ctx, uid, views, stats)
}
