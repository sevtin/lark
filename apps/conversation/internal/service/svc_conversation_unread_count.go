package service

import (
	"context"
	"log/slog"
	"time"

	pb "lark/pkg/proto/pb_conversation"
)

func (s *conversationService) UnreadCount(ctx context.Context, req *pb.UnreadCountReq) (*pb.UnreadCountResp, error) {
	started := time.Now()
	var batches, sources, projections int
	var projectionTime time.Duration
	data := new(pb.UnreadCountData)
	err := s.walkListSources(ctx, req.Uid, false, func(items []*conversationSource) error {
		batches++
		sources += len(items)
		batch := make([]*conversationSource, 0, len(items))
		for _, item := range items {
			if item == nil || item.head.MsgSeq <= max(item.historyLower(), item.read.ReadSeq) ||
				item.settings.DeletedTs > 0 && item.head.MsgSeq <= item.settings.HiddenSeq {
				continue
			}
			version, err := item.projectionFingerprint()
			if err != nil {
				return err
			}
			item.projectionVersion = version
			batch = append(batch, item)
		}
		if len(batch) == 0 {
			return nil
		}
		projections += len(batch)
		begin := time.Now()
		err := s.resolveProjections(ctx, req.Uid, batch)
		projectionTime += time.Since(begin)
		if err != nil {
			return err
		}
		// 未读不再缓存；边界换算可能访问变化中的删除/名单，累加前核对当前批完整消息源。
		after, err := s.messageSources(ctx, req.Uid, sourceIDs(batch))
		if err != nil {
			return err
		}
		if err := validateMessageSources(batch, after); err != nil {
			return err
		}
		for _, item := range batch {
			if item.visible() {
				data.UnreadCount += item.unread
			}
		}
		return nil
	})
	slog.DebugContext(ctx, "conversation unread count",
		"batches", batches, "sources", sources, "projections", projections,
		"projection_duration", projectionTime, "duration", time.Since(started), "failed", err != nil)
	if err != nil {
		return nil, queryError("count unread conversations", err)
	}
	return &pb.UnreadCountResp{Data: data}, nil
}
