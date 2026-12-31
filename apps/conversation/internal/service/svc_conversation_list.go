package service

import (
	"context"
	"log/slog"
	"strconv"
	"strings"
	"time"

	"lark/domain/cache"
	"lark/pkg/constant"
	pb "lark/pkg/proto/pb_conversation"
)

const (
	// defaultConversationListPageSize 是普通列表的默认页大小。
	defaultConversationListPageSize = 20
	// maxConversationListPageSize 是一次会话列表请求允许返回的最大条数。
	maxConversationListPageSize = 500
	// conversationScanBatchSize 是排序及未读汇总扫描个人会话时每批读取的条数。
	conversationScanBatchSize = 500
)

func (s *conversationService) List(ctx context.Context, req *pb.ListReq) (*pb.ListResp, error) {
	started := time.Now()
	defer func() {
		if s.query.DB == nil || !slog.Default().Enabled(ctx, slog.LevelDebug) {
			return
		}
		pool, err := s.query.DB.DB()
		if err != nil {
			return
		}
		stats := pool.Stats()
		slog.DebugContext(ctx, "conversation list pool", "duration", time.Since(started),
			"open", stats.OpenConnections, "in_use", stats.InUse, "idle", stats.Idle,
			"wait_count", stats.WaitCount, "wait_duration", stats.WaitDuration,
			"max_idle_closed", stats.MaxIdleClosed, "max_idle_time_closed", stats.MaxIdleTimeClosed)
	}()
	limit := int(req.Limit)
	if limit == 0 {
		limit = defaultConversationListPageSize
	}
	limit = min(limit, maxConversationListPageSize)
	cursor, valid := parseActivityCursor(req.Cursor)
	if !valid {
		return invalidListCursor(), nil
	}
	var page *cache.ActivityPage
	var err error
	if req.RecentFirst {
		page, err = s.loadRecentActivityPage(ctx, req.Uid, req.Cursor, limit, cursor)
	} else {
		page, err = s.loadActivityPage(ctx, req.Uid, req.Cursor, limit, cursor)
	}
	if err != nil {
		return nil, queryError("read conversation activity order", err)
	}
	data := &pb.ListData{Items: make([]*pb.ConversationItem, 0, len(page.IDs)), HasMore: page.HasMore, NextCursor: page.NextCursor, LatestCursor: page.LatestCursor}
	if len(page.IDs) == 0 {
		logListResult(ctx, req.RecentFirst, len(page.IDs), len(data.Items))
		return &pb.ListResp{Data: data}, nil
	}
	results, err := s.listItems(ctx, req.Uid, page.IDs)
	if err != nil {
		return nil, queryError("read conversation page", err)
	}
	for _, item := range results {
		if item != nil {
			data.Items = append(data.Items, item)
		}
	}
	logListResult(ctx, req.RecentFirst, len(page.IDs), len(data.Items))
	return &pb.ListResp{Data: data}, nil
}

func logListResult(ctx context.Context, recentFirst bool, pageIDs int, returned int) {
	slog.DebugContext(ctx, "conversation list result", "recent_first", recentFirst,
		"page_ids", pageIDs, "returned", returned)
}

func (s *conversationService) loadActivityPage(ctx context.Context, uid int64, rawCursor string, limit int, cursor activityCursor) (*cache.ActivityPage, error) {
	loader := func(loadCtx context.Context) (*cache.ActivityPage, error) {
		return s.buildActivityPage(loadCtx, uid, limit, cursor)
	}
	if s.query.ActivityPages == nil {
		return loader(ctx)
	}
	return s.query.ActivityPages.LoadOrBuild(ctx, uid, rawCursor, limit, loader)
}

func (s *conversationService) loadRecentActivityPage(ctx context.Context, uid int64, rawCursor string, limit int, cursor activityCursor) (*cache.ActivityPage, error) {
	loader := func(loadCtx context.Context) (*cache.ActivityPage, error) {
		return s.buildRecentActivityPage(loadCtx, uid, limit, cursor)
	}
	if s.query.ActivityPages == nil {
		return loader(ctx)
	}
	return s.query.ActivityPages.LoadOrBuild(ctx, uid, "recent:"+rawCursor, limit, loader)
}

func (s *conversationService) buildActivityPage(ctx context.Context, uid int64, limit int, cursor activityCursor) (*cache.ActivityPage, error) {
	started := time.Now()
	stats := &activityOrderStats{}
	order, err := s.activityOrderEntriesMeasured(ctx, uid, cursor.time, stats)
	if err != nil {
		return nil, err
	}
	ids := make([]uint64, 0, limit)
	page := &cache.ActivityPage{}
	for _, entry := range order {
		if entry.lastTime == 0 {
			continue
		}
		position := activityPosition{time: entry.lastTime, id: entry.id}
		if !position.after(cursor) {
			continue
		}
		if len(ids) == limit {
			page.HasMore = true
			break
		}
		ids = append(ids, entry.id)
		cursor = position
	}
	page.IDs = ids
	page.NextCursor = cursor.String()
	logActivityOrder(ctx, false, stats, len(order), len(ids), time.Since(started))
	return page, nil
}

func (s *conversationService) buildRecentActivityPage(ctx context.Context, uid int64, limit int, cursor activityCursor) (*cache.ActivityPage, error) {
	started := time.Now()
	stats := &activityOrderStats{}
	order, err := s.activityOrderEntriesMeasured(ctx, uid, 0, stats)
	if err != nil {
		return nil, err
	}
	page := recentActivityPage(order, limit, cursor)
	logActivityOrder(ctx, true, stats, len(order), len(page.IDs), time.Since(started))
	return page, nil
}

func logActivityOrder(ctx context.Context, recentFirst bool, stats *activityOrderStats, ordered int, pageIDs int, duration time.Duration) {
	slog.DebugContext(ctx, "conversation activity order", "recent_first", recentFirst,
		"candidate_ids", stats.candidates, "scan_batches", stats.batches,
		"scan_attempts", stats.attempts, "exceptional_previews", stats.exceptional,
		"recovered_previews", stats.recovered,
		"sort_duration", stats.sortTime, "ordered", ordered, "page_ids", pageIDs,
		"duration", duration)
}

func recentActivityPage(order []conversationOrderEntry, limit int, cursor activityCursor) *cache.ActivityPage {
	zeroCursor := (activityCursor{}).String()
	page := &cache.ActivityPage{NextCursor: cursor.String(), LatestCursor: zeroCursor}
	for i := len(order) - 1; i >= 0; i-- {
		entry := order[i]
		if entry.lastTime == 0 {
			continue
		}
		position := activityPosition{time: entry.lastTime, id: entry.id}
		if page.LatestCursor == zeroCursor {
			page.LatestCursor = position.String()
		}
		if cursor != (activityCursor{}) && !position.before(cursor) {
			continue
		}
		if len(page.IDs) == limit {
			page.HasMore = true
			break
		}
		page.IDs = append(page.IDs, entry.id)
		page.NextCursor = position.String()
	}
	return page
}

type activityPosition struct{ time, id uint64 }

func (p activityPosition) after(other activityPosition) bool {
	return p.time > other.time || p.time == other.time && p.id > other.id
}

func (p activityPosition) before(other activityPosition) bool {
	return p.time < other.time || p.time == other.time && p.id < other.id
}

type activityCursor = activityPosition

func (c activityPosition) String() string {
	return strconv.FormatUint(c.time, 10) + ":" + strconv.FormatUint(c.id, 10)
}

func parseActivityCursor(raw string) (activityCursor, bool) {
	if raw == "" {
		return activityCursor{}, true
	}
	parts := strings.Split(raw, ":")
	if len(parts) != 2 {
		return activityCursor{}, false
	}
	values := make([]uint64, 2)
	for i, part := range parts {
		value, err := strconv.ParseUint(part, 10, 64)
		if err != nil {
			return activityCursor{}, false
		}
		values[i] = value
	}
	return activityCursor{time: values[0], id: values[1]}, true
}

func invalidListCursor() *pb.ListResp {
	return &pb.ListResp{Code: constant.CONVERSATION_RESULT_CURSOR_INVALID, Msg: "活动游标无效"}
}
