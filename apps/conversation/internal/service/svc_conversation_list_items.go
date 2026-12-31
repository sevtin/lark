package service

import (
	"context"
	"fmt"
	"log/slog"
	"slices"
	"time"

	"lark/domain/cache"
	dto "lark/pkg/proto/dto_msg"
	pb "lark/pkg/proto/pb_conversation"
	historypb "lark/pkg/proto/pb_history"
	msg "lark/pkg/proto/pb_msg"
)

// Materialize only this page; ordinary reads allow bounded source delay without holding a transaction.
func (s *conversationService) listItems(ctx context.Context, uid int64, ids []uint64) ([]*pb.ConversationItem, error) {
	ids = slices.Clone(ids)
	return s.query.Lists.Coalesce(ctx, uid, ids, func(loadCtx context.Context) ([]*pb.ConversationItem, error) {
		return s.retryListItems(loadCtx, uid, ids)
	})
}

func (s *conversationService) retryListItems(ctx context.Context, uid int64, ids []uint64) ([]*pb.ConversationItem, error) {
	for attempt := range listReadAttempts {
		if err := waitListReadRetry(ctx, attempt); err != nil {
			return nil, err
		}
		items, err := s.materializeItems(ctx, uid, ids)
		if err == errListChanged {
			continue
		}
		return items, err
	}
	return nil, errListChanged
}
func (s *conversationService) materializeItems(ctx context.Context, uid int64, ids []uint64) ([]*pb.ConversationItem, error) {
	started := time.Now()
	out := make([]*pb.ConversationItem, len(ids))
	if len(ids) == 0 {
		return out, nil
	}
	views, err := s.detailSources(ctx, uid, ids)
	if err != nil {
		return nil, err
	}
	versionDuration := time.Since(started)
	keys := make([]cache.ConversationProjectionKey, 0, len(views))
	for _, v := range views {
		if v != nil {
			keys = append(keys, cache.ConversationProjectionKey{ConvID: v.info.ConvId, Version: v.version})
		}
	}
	cached, err := s.query.Lists.ReadBatch(ctx, uid, keys)
	if err != nil {
		return nil, err
	}
	cacheDuration := time.Since(started) - versionDuration
	hits := 0
	for i, v := range views {
		if v != nil && cached[v.info.ConvId] != nil {
			hits++
			out[i] = cached[v.info.ConvId]
			views[i] = nil
		}
	}
	if hits == len(keys) {
		slog.DebugContext(ctx, "conversation list details", "ids", len(ids), "cache_hits", hits,
			"version_duration", versionDuration, "cache_duration", cacheDuration,
			"cold_duration", time.Duration(0), "total_duration", time.Since(started))
		return out, nil
	}
	if err := s.hydrateDetails(ctx, uid, views); err != nil {
		return nil, err
	}
	if err := s.resolveProjections(ctx, uid, views); err != nil {
		return nil, err
	}
	positions := map[uint64]uint64{}
	for _, v := range views {
		if v != nil && v.visible() && v.projection.LastSeq > 0 {
			positions[v.info.ConvId] = v.projection.LastSeq
		}
	}
	var messages []*msg.MessagePreview
	// A fully cached or empty page needs no message-body RPC.
	if len(positions) > 0 {
		bodyPositions := make([]*dto.MessagePosition, 0, len(positions))
		for id, seq := range positions {
			bodyPositions = append(bodyPositions, &dto.MessagePosition{ConvId: id, MsgSeq: seq})
		}
		response, err := s.query.History.MessageBodies(ctx, &historypb.MessageBodiesReq{Uid: uid, Positions: bodyPositions})
		if err != nil {
			return nil, err
		}
		if response == nil || response.Code != 0 {
			return nil, fmt.Errorf("missing message bodies response")
		}
		messages = response.Data
	}
	if len(messages) != len(positions) {
		return nil, errListChanged
	}
	byID := map[uint64]*msg.MessagePreview{}
	for _, m := range messages {
		if m == nil || m.MsgSeq == 0 || positions[m.ConvId] != m.MsgSeq || byID[m.ConvId] != nil || m.Status != msg.MsgStatus_MSG_STATUS_NORMAL {
			return nil, fmt.Errorf("preview message does not match requested position")
		}
		byID[m.ConvId] = m
	}
	writeKeys := make([]cache.ConversationProjectionKey, 0, len(views))
	writeItems := make([]*pb.ConversationItem, 0, len(views))
	for i, v := range views {
		if v != nil && v.visible() {
			out[i] = v.listItem(byID[v.info.ConvId])
			writeKeys = append(writeKeys, cache.ConversationProjectionKey{ConvID: v.info.ConvId, Version: v.version})
			writeItems = append(writeItems, out[i])
		}
	}
	if err := s.validateDetails(ctx, uid, views); err != nil {
		return nil, err
	}
	if err := s.query.Lists.WriteBatch(ctx, uid, writeKeys, writeItems); err != nil {
		return nil, err
	}
	slog.DebugContext(ctx, "conversation list details", "ids", len(ids), "cache_hits", hits,
		"version_duration", versionDuration, "cache_duration", cacheDuration,
		"cold_duration", time.Since(started)-versionDuration-cacheDuration,
		"total_duration", time.Since(started))
	return out, nil
}

func (v *conversationSource) listItem(last *msg.MessagePreview) *pb.ConversationItem {
	return &pb.ConversationItem{
		Conversation: v.info,
		Settings: &pb.ListSettings{
			Uid:           v.settings.Uid,
			ConvId:        v.settings.ConvId,
			ConvType:      v.settings.ConvType,
			GroupVer:      v.settings.GroupVer,
			RemovedTs:     v.settings.RemovedTs,
			Remark:        v.settings.Remark,
			MemberStatus:  v.settings.MemberStatus,
			Role:          v.settings.Role,
			MinVisibleSeq: v.settings.MinVisibleSeq,
			ClearSeq:      v.settings.ClearSeq,
			StateVer:      v.settings.StateVer,
			UnreadMark:    v.settings.UnreadMark,
			MuteUntilTs:   v.settings.MuteUntilTs,
			FolderId:      v.settings.FolderId,
			PinnedOrder:   v.settings.PinnedOrder,
			HiddenSeq:     v.settings.HiddenSeq,
		},
		Last:        last,
		UnreadCount: v.unread,
	}
}
