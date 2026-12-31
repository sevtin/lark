package service

import (
	"context"
	"errors"
	"fmt"
	"time"

	"golang.org/x/sync/errgroup"

	"lark/domain/cache"
	"lark/pkg/msgpolicy"
	group "lark/pkg/proto/dto_group"
	dto "lark/pkg/proto/dto_msg"
	historypb "lark/pkg/proto/pb_history"
)

const (
	listReadAttempts   = 6
	listReadRetryDelay = 20 * time.Millisecond
)

// 给正在提交的消息突发留出时间；仍须重新核对版本，不返回失配投影。
func waitListReadRetry(ctx context.Context, attempt int) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if attempt == 0 {
		return nil
	}
	timer := time.NewTimer(listReadRetryDelay << (attempt - 1))
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

var errListChanged = errors.New("conversation changed during projection read")

type conversationSource struct {
	info              *group.ConversationListInfo
	settings          *group.ConversationListSettings
	head              *dto.CommitPosition
	read              *dto.ReadPosition
	pointers          []*dto.SummaryPointer
	epoch             string
	version           string
	projectionVersion string
	projection        *cache.ConversationProjection
	unread            uint64
}
type messageListSource struct {
	epoch    string
	heads    map[uint64]*dto.CommitPosition
	reads    map[uint64]*dto.ReadPosition
	pointers map[uint64][]*dto.SummaryPointer
}

func (s *conversationService) messageSources(ctx context.Context, uid int64, ids []uint64) (*messageListSource, error) {
	return s.readMessageSources(ctx, uid, ids, false)
}

func (s *conversationService) readMessageSources(ctx context.Context, uid int64, ids []uint64, versionsOnly bool) (*messageListSource, error) {
	response, err := s.query.History.MessageSources(ctx, &historypb.MessageSourcesReq{Uid: uid, ConvIds: ids, VersionsOnly: versionsOnly})
	if err != nil {
		return nil, err
	}
	if response == nil || response.Code != 0 || response.Data == nil {
		return nil, fmt.Errorf("missing message source response")
	}
	return sourceFromData(response.Data), nil
}

func sourceFromData(data *historypb.MessageSourcesData) *messageListSource {
	heads, reads, pointers := data.Heads, data.Reads, data.Pointers
	out := &messageListSource{epoch: data.Epoch, heads: map[uint64]*dto.CommitPosition{}, reads: map[uint64]*dto.ReadPosition{}, pointers: map[uint64][]*dto.SummaryPointer{}}
	for _, row := range heads {
		out.heads[row.ConvId] = row
	}
	for _, row := range reads {
		out.reads[row.ConvId] = row
	}
	for _, row := range pointers {
		out.pointers[row.ConvId] = append(out.pointers[row.ConvId], row)
	}
	return out
}
func (v *conversationSource) setMessageState(source *messageListSource) {
	id := v.info.ConvId
	v.epoch = source.epoch
	v.head = source.heads[id]
	if v.head == nil {
		v.head = &dto.CommitPosition{ConvId: id}
	}
	v.read = source.reads[id]
	if v.read == nil {
		v.read = &dto.ReadPosition{ConvId: id}
	}
	v.pointers = source.pointers[id]
}
func (v *conversationSource) historyLower() uint64 {
	lower := max(v.info.ClearSeq, v.settings.ClearSeq)
	minimum := v.settings.MinVisibleSeq
	return msgpolicy.HistoryLower(minimum, lower)
}

// Sources are small SQL projections; no message body or history is read here.
func (s *conversationService) chatSources(ctx context.Context, uid int64, ids []uint64) ([]*conversationSource, error) {
	return s.readChatSources(ctx, uid, ids, false)
}

func (s *conversationService) readChatSources(ctx context.Context, uid int64, ids []uint64, projectionOnly bool) ([]*conversationSource, error) {
	out := make([]*conversationSource, len(ids))
	if len(ids) == 0 {
		return out, nil
	}
	var settings []*group.ConversationListSettings
	var infos []*group.ConversationListInfo
	g, loadCtx := errgroup.WithContext(ctx)
	g.Go(func() error {
		var err error
		if projectionOnly {
			settings, err = s.query.Users.FindProjectionSettings(loadCtx, uint64(uid), ids)
		} else {
			settings, err = s.query.Users.FindListSettings(loadCtx, uint64(uid), ids)
		}
		return err
	})
	g.Go(func() error {
		var err error
		if projectionOnly {
			infos, err = s.conversations.FindProjectionInfo(loadCtx, ids)
		} else {
			infos, err = s.conversations.FindListInfo(loadCtx, ids)
		}
		return err
	})
	if err := g.Wait(); err != nil {
		return nil, err
	}
	settingsByID := map[uint64]*group.ConversationListSettings{}
	infoByID := map[uint64]*group.ConversationListInfo{}
	for _, row := range settings {
		settingsByID[row.ConvId] = row
	}
	for _, row := range infos {
		infoByID[row.ConvId] = row
	}
	for i, id := range ids {
		v := &conversationSource{info: infoByID[id], settings: settingsByID[id]}
		if v.info == nil || v.settings == nil {
			continue
		}
		out[i] = v
	}
	return out, nil
}
func mergeSources(views []*conversationSource, source *messageListSource) error {
	for _, v := range views {
		if v == nil {
			continue
		}
		v.setMessageState(source)
		var err error
		v.version, err = v.listFingerprint()
		if err != nil {
			return err
		}
		v.projectionVersion, err = v.projectionFingerprint()
		if err != nil {
			return err
		}
	}
	return nil
}
func (s *conversationService) listSources(ctx context.Context, uid int64, ids []uint64) ([]*conversationSource, error) {
	views, source, err := s.loadSources(ctx, uid, ids, false)
	if err != nil {
		return nil, err
	}
	if err := mergeSources(views, source); err != nil {
		return nil, err
	}
	return views, nil
}

// loadSources reads chat and message sources concurrently for a single batch.
func (s *conversationService) loadSources(ctx context.Context, uid int64, ids []uint64, projectionOnly bool) ([]*conversationSource, *messageListSource, error) {
	var views []*conversationSource
	var source *messageListSource
	g, loadCtx := errgroup.WithContext(ctx)
	g.Go(func() error {
		var err error
		views, err = s.readChatSources(loadCtx, uid, ids, projectionOnly)
		return err
	})
	g.Go(func() error {
		var err error
		source, err = s.messageSources(loadCtx, uid, ids)
		return err
	})
	if err := g.Wait(); err != nil {
		return nil, nil, err
	}
	return views, source, nil
}
func (s *conversationService) walkListSources(ctx context.Context, uid int64, forOrder bool, visit func([]*conversationSource) error) error {
	var after uint64
	for {
		ids, err := s.query.Users.ListIDs(ctx, uint64(uid), after, conversationScanBatchSize)
		if err != nil {
			return err
		}
		if len(ids) == 0 {
			return nil
		}
		// visit 在整批校验成功后才累加结果。版本变化只重读当前批，不重扫先前的会话。
		for attempt := range listReadAttempts {
			if err := waitListReadRetry(ctx, attempt); err != nil {
				return err
			}
			var rows []*conversationSource
			var loadErr error
			if forOrder && s.query.Activity != nil {
				rows, loadErr = s.orderSources(ctx, uid, ids)
			} else {
				rows, loadErr = s.projectionSources(ctx, uid, ids)
			}
			if loadErr != nil {
				return loadErr
			}
			err = visit(rows)
			if !errors.Is(err, errListChanged) {
				break
			}
		}
		if err != nil {
			return err
		}
		if len(ids) < conversationScanBatchSize {
			return nil
		}
		after = ids[len(ids)-1]
	}
}

func (s *conversationService) orderSources(ctx context.Context, uid int64, ids []uint64) ([]*conversationSource, error) {
	var views []*conversationSource
	var source *messageListSource
	g, loadCtx := errgroup.WithContext(ctx)
	g.Go(func() error {
		var err error
		views, err = s.readChatSources(loadCtx, uid, ids, true)
		return err
	})
	g.Go(func() error {
		var err error
		source, err = s.query.Activity.ReadSources(loadCtx, uint64(uid), ids)
		return err
	})
	if err := g.Wait(); err != nil {
		return nil, err
	}
	for _, v := range views {
		if v != nil {
			v.setMessageState(source)
		}
	}
	return views, nil
}

// Whole-list ordering and unread totals need boundaries and scalar settings,
// not names, avatars, remarks or other display fields for every conversation.
func (s *conversationService) projectionSources(ctx context.Context, uid int64, ids []uint64) ([]*conversationSource, error) {
	views, source, err := s.loadSources(ctx, uid, ids, true)
	if err != nil {
		return nil, err
	}
	for _, v := range views {
		if v == nil {
			continue
		}
		v.setMessageState(source)
	}
	return views, nil
}
