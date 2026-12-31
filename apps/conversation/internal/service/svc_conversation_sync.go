package service

import (
	"context"
	"errors"
	"log/slog"
	"strconv"
	"time"

	"golang.org/x/sync/errgroup"

	"fmt"
	"lark/domain/cache"
	"lark/pkg/constant"
	dto "lark/pkg/proto/dto_group"
	pb "lark/pkg/proto/pb_conversation"
	history "lark/pkg/proto/pb_history"
)

const (
	// defaultSyncDiscoveryPageSize 是同步发现请求省略条数时使用的每页候选数。
	defaultSyncDiscoveryPageSize = 50
	// maxSyncDiscoveryPageSize 限制同步发现每页返回的候选数。
	maxSyncDiscoveryPageSize = 500
	// maxSyncCandidateBatches 限制一次增量发现读取候选的次数，跨两个来源累计。
	maxSyncCandidateBatches = 8
)

// Sync discovers one bounded page. List only materializes IDs; the client commits
// a baseline after applying all pages, together with its local records.
func (s *conversationService) Sync(ctx context.Context, req *pb.SyncReq) (*pb.SyncResp, error) {
	epoch, err := s.query.State.Epoch(ctx)
	if err != nil {
		return nil, queryError("read chat data epoch", err)
	}
	source, err := s.query.History.MessageSources(ctx, &history.MessageSourcesReq{Uid: req.Uid, VersionsOnly: true})
	if err != nil {
		return nil, queryError("read message data epoch", err)
	}
	if source.Code != 0 || source.GetData().GetEpoch() != epoch {
		return nil, queryError("validate common data epoch", fmt.Errorf("chat/message data epochs differ"))
	}
	positions, err := s.syncPositions(ctx)
	if err != nil {
		return nil, queryError("read conversation sync positions", err)
	}
	var state *cache.ConversationSyncCursor
	if req.Cursor != "" {
		state, err = s.query.SyncCursors.Read(ctx, req.Uid, "page", req.Cursor)
		if errors.Is(err, cache.ErrConversationCursorInvalid) {
			return invalidSyncCursor(), nil
		}
		if err != nil {
			return nil, queryError("read conversation sync page", err)
		}
		if !validSyncPositions(state.Positions, positions) {
			return invalidSyncCursor(), nil
		}
	} else {
		state = &cache.ConversationSyncCursor{Positions: positions, Full: true}
		if req.SyncToken != "" {
			previous, readErr := s.query.SyncCursors.Read(ctx, req.Uid, "baseline", req.SyncToken)
			if readErr != nil && !errors.Is(readErr, cache.ErrConversationCursorInvalid) {
				return nil, queryError("read conversation sync baseline", readErr)
			}
			if previous != nil && validSyncPositions(previous.Positions, positions) {
				state.Full = false
				state.Previous = previous.Positions
				if previous.Positions["chat"] == positions["chat"] && previous.Positions["message"] == positions["message"] {
					return &pb.SyncResp{Data: &pb.SyncData{SyncToken: req.SyncToken, ServerEpoch: epoch}}, nil
				}
			}
		}
	}
	limit := int(req.Limit)
	if limit == 0 {
		limit = defaultSyncDiscoveryPageSize
	}
	limit = min(limit, maxSyncDiscoveryPageSize)
	data := &pb.SyncData{Full: state.Full, ServerEpoch: epoch}
	if state.Full {
		ids, err := s.query.Users.ListIDs(ctx, uint64(req.Uid), state.AfterID, limit+1)
		if err != nil {
			return nil, queryError("page full conversation IDs", err)
		}
		data.HasMore = len(ids) > limit
		ids = ids[:min(len(ids), limit)]
		for _, id := range ids {
			data.ChangedIds = append(data.ChangedIds, strconv.FormatUint(id, 10))
			state.AfterID = id
		}
	} else if err := s.syncChangesPage(ctx, req.Uid, state, data, limit); err != nil {
		return nil, queryError("page conversation changes", err)
	}
	data.SyncToken, data.NextCursor, err = s.query.SyncCursors.Publish(ctx, req.Uid, state, data.HasMore)
	if err != nil {
		return nil, queryError("publish conversation sync checkpoint", err)
	}
	return &pb.SyncResp{Data: data}, nil
}

func invalidSyncCursor() *pb.SyncResp {
	return &pb.SyncResp{Code: constant.CONVERSATION_RESULT_CURSOR_INVALID, Msg: "同步游标无效或已过期"}
}
func validSyncPositions(previous map[string]cache.ConversationIndexPosition, current map[string]cache.ConversationIndexPosition) bool {
	for _, name := range []string{"chat", "message"} {
		old, exists := previous[name]
		now := current[name]
		if !exists || old.StateID != now.StateID || old.Revision > now.Revision {
			return false
		}
	}
	return true
}
func (s *conversationService) syncPositions(ctx context.Context) (map[string]cache.ConversationIndexPosition, error) {
	var chat, message *dto.ConversationSyncPosition
	g, loadCtx := errgroup.WithContext(ctx)
	g.Go(func() error {
		var err error
		chat, err = s.query.Clock.Read(loadCtx)
		return err
	})
	g.Go(func() error {
		var err error
		message, err = s.messageSyncPosition(loadCtx)
		return err
	})
	if err := g.Wait(); err != nil {
		return nil, err
	}
	return map[string]cache.ConversationIndexPosition{
		"chat":    {StateID: chat.StateId, Revision: chat.Revision},
		"message": {StateID: message.StateId, Revision: message.Revision},
	}, nil
}

func (s *conversationService) syncChangesPage(ctx context.Context, uid int64, state *cache.ConversationSyncCursor, data *pb.SyncData, limit int) error {
	// sourceCount 是会话同步依次扫描的来源数，包括会话库和消息库。
	const sourceCount = 2
	names := []string{"chat", "message"}
	emitted := make(map[uint64]bool, limit)
	messageTake := 0
	messageRead, messageScanned, messageEmitted := 0, 0, 0
	started := time.Now()
	for work := 0; work < maxSyncCandidateBatches && state.Source < sourceCount && len(emitted) < limit; work++ {
		name := names[state.Source]
		take := limit - len(emitted)
		var rows []*dto.ConversationSyncChange
		var err error
		if state.Source == 0 {
			rows, err = s.query.ChatChanges.Page(
				ctx, uint64(uid), state.Previous[name].Revision, state.Positions[name].Revision,
				state.Revision, state.ConvID, state.Owner, take,
			)
		} else {
			take = max(take, messageTake)
			rows, err = s.messageSyncChanges(
				ctx, uid, state.Previous[name].Revision, state.Positions[name].Revision,
				state.Revision, state.ConvID, state.Owner, take,
			)
		}
		if err != nil {
			return err
		}
		ids := make([]uint64, 0, len(rows))
		for _, row := range rows {
			ids = append(ids, row.ConvId)
		}
		active, err := s.query.Users.FindActiveIDs(ctx, uint64(uid), ids)
		if err != nil {
			return err
		}
		owned := make(map[uint64]bool, len(active))
		for _, id := range active {
			owned[id] = true
		}
		before := len(emitted)
		scanned := 0
		for _, row := range rows {
			if len(emitted) == limit {
				break
			}
			scanned++
			state.Revision, state.ConvID, state.Owner = row.Revision, row.ConvId, row.Uid
			if emitted[row.ConvId] {
				continue
			}
			if owned[row.ConvId] {
				data.ChangedIds = append(data.ChangedIds, strconv.FormatUint(row.ConvId, 10))
				emitted[row.ConvId] = true
			} else if row.Uid == uint64(uid) {
				data.RemovedIds = append(data.RemovedIds, strconv.FormatUint(row.ConvId, 10))
				emitted[row.ConvId] = true
			}
		}
		if state.Source == 1 {
			messageRead += len(rows)
			messageScanned += scanned
			messageEmitted += len(emitted) - before
			// 归属过滤后仍缺少结果时扩大下一批，减少稀疏变化的空续页。
			messageTake = min(conversationScanBatchSize, take*2)
		}
		// 批次可能在填满本页前已预取后续候选，游标只推进到实际扫描的位置。
		if scanned == len(rows) && len(rows) < take {
			state.Source++
			state.Revision, state.ConvID, state.Owner = 0, 0, 0
		}
	}
	data.HasMore = state.Source < sourceCount
	slog.DebugContext(ctx, "conversation sync candidate page",
		"message_candidates", messageRead, "message_scanned", messageScanned, "message_emitted", messageEmitted,
		"has_more", data.HasMore, "duration", time.Since(started))
	return nil
}
