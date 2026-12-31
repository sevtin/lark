package service

import (
	"context"
	"fmt"
	"time"

	"golang.org/x/sync/errgroup"

	historyclient "lark/apps/history/client"
	"lark/domain/po"
	"lark/domain/query"
	"lark/domain/repo"
	dto "lark/pkg/proto/dto_msg"
	historypb "lark/pkg/proto/pb_history"
)

// ConversationActivity 将消息摘要异步投影到 chat，仅供排序；权限和详情仍由当前源判断。
type ConversationActivity struct {
	state    repo.ServiceStateRepository
	history  historyclient.MessageQueryClient
	public   repo.ConversationPublicActivityRepository
	personal repo.ConversationPersonalActivityRepository
	query    query.ConversationActivityQuery
	now      func() time.Time
}

const activityRecheckInterval = 30 * time.Minute

func NewConversationActivity(
	state repo.ServiceStateRepository,
	history historyclient.MessageQueryClient,
	public repo.ConversationPublicActivityRepository,
	personal repo.ConversationPersonalActivityRepository,
	activityQuery query.ConversationActivityQuery,
) *ConversationActivity {
	return &ConversationActivity{
		state:    state,
		history:  history,
		public:   public,
		personal: personal,
		query:    activityQuery,
		now:      time.Now,
	}
}

func (a *ConversationActivity) CandidateIDs(ctx context.Context, uid uint64, afterTime uint64) ([]uint64, error) {
	return a.query.CandidateIDs(ctx, uid, afterTime)
}

func (a *ConversationActivity) source(ctx context.Context, uid uint64, ids []uint64, chatEpoch string) (*messageListSource, error) {
	response, err := a.history.MessageSources(ctx, &historypb.MessageSourcesReq{Uid: int64(uid), ConvIds: ids})
	if err != nil {
		return nil, fmt.Errorf("read message activity source: %w", err)
	}
	if response == nil || response.Code != 0 || response.Data == nil || response.Data.Epoch == "" {
		return nil, fmt.Errorf("invalid message activity source response")
	}
	if chatEpoch != response.Data.Epoch {
		return nil, fmt.Errorf("conversation activity source epoch mismatch")
	}
	return sourceFromData(response.Data), nil
}

func publicActivity(source *messageListSource, ids []uint64) []po.ConversationPublicActivity {
	rows := make([]po.ConversationPublicActivity, 0, len(ids))
	for _, id := range ids {
		row := po.ConversationPublicActivity{ConvId: id, SourceEpoch: source.epoch}
		if head := source.heads[id]; head != nil {
			row.MsgSeq, row.EventSeq = head.MsgSeq, head.EventSeq
		}
		for _, pointer := range source.pointers[id] {
			if pointer.AudienceUid == 0 {
				row.PreviewMsgSeq = pointer.MsgSeq
				row.PreviewVisibleFromSeq = pointer.VisibleFromSeq
				row.PreviewSrvTs = pointer.SrvTs
			}
		}
		rows = append(rows, row)
	}
	return rows
}

func personalActivity(source *messageListSource, uid uint64, ids []uint64) []po.ConversationPersonalActivity {
	rows := make([]po.ConversationPersonalActivity, 0, len(ids))
	for _, id := range ids {
		row := po.ConversationPersonalActivity{Uid: uid, ConvId: id, SourceEpoch: source.epoch}
		if head := source.heads[id]; head != nil {
			row.SourceEventSeq = head.EventSeq
		}
		if read := source.reads[id]; read != nil {
			row.HasDeletes = read.HasDeletes
			row.SourceStateVer = read.StateVer
		}
		for _, pointer := range source.pointers[id] {
			if pointer.AudienceUid == uid {
				row.PreviewMsgSeq = pointer.MsgSeq
				row.PreviewVisibleFromSeq = pointer.VisibleFromSeq
				row.PreviewSrvTs = pointer.SrvTs
			}
		}
		rows = append(rows, row)
	}
	return rows
}

// Refresh 始终从权威源读取最新快照；事件仅负责指出受影响的会话和明确目标。
func (a *ConversationActivity) Refresh(ctx context.Context, convID uint64, uids []uint64) error {
	ids := []uint64{convID}
	chatEpoch, err := a.state.Epoch(ctx)
	if err != nil {
		return err
	}
	shared, err := a.source(ctx, 0, ids, chatEpoch)
	if err != nil {
		return err
	}
	if err := a.public.UpsertBatch(ctx, publicActivity(shared, ids)); err != nil {
		return err
	}
	rows := make([]po.ConversationPersonalActivity, len(uids))
	jobs, loadCtx := errgroup.WithContext(ctx)
	jobs.SetLimit(8)
	for i, uid := range uids {
		jobs.Go(func() error {
			personal, err := a.source(loadCtx, uid, ids, chatEpoch)
			if err != nil {
				return err
			}
			rows[i] = personalActivity(personal, uid, ids)[0]
			return nil
		})
	}
	if err := jobs.Wait(); err != nil {
		return err
	}
	return a.personal.UpsertBatch(ctx, rows)
}

// ReadSources 对首次遇到的个人会话惰性回填；之后排序只需 chat 的本地读模型。
func (a *ConversationActivity) ReadSources(ctx context.Context, uid uint64, ids []uint64) (*messageListSource, error) {
	chatEpoch, err := a.state.Epoch(ctx)
	if err != nil {
		return nil, err
	}
	rows, err := a.query.ForUser(ctx, uid, ids)
	if err != nil {
		return nil, err
	}
	cutoff := uint64(a.now().Add(-activityRecheckInterval).UnixMilli())
	byID := make(map[uint64]query.ActivityRow, len(rows))
	for _, row := range rows {
		byID[row.ConvID] = row
	}
	source := &messageListSource{
		epoch:    chatEpoch,
		heads:    make(map[uint64]*dto.CommitPosition, len(ids)),
		reads:    make(map[uint64]*dto.ReadPosition, len(ids)),
		pointers: make(map[uint64][]*dto.SummaryPointer, len(ids)),
	}
	missing := make([]uint64, 0)
	for _, id := range ids {
		row, exists := byID[id]
		if !exists || row.PublicID == nil || row.PersonalID == nil ||
			row.PublicEpoch != chatEpoch || row.PersonalEpoch != chatEpoch ||
			row.PublicRefreshedTs < cutoff || row.PersonalRefreshedTs < cutoff {
			missing = append(missing, id)
			continue
		}
		source.heads[id] = &dto.CommitPosition{ConvId: id, MsgSeq: row.MsgSeq}
		source.reads[id] = &dto.ReadPosition{ConvId: id, HasDeletes: row.HasDeletes}
		if row.PublicPreviewSeq != 0 {
			source.pointers[id] = append(source.pointers[id], &dto.SummaryPointer{ConvId: id, MsgSeq: row.PublicPreviewSeq, VisibleFromSeq: row.PublicVisibleFromSeq, SrvTs: row.PublicPreviewTime})
		}
		if row.PersonalPreviewSeq != 0 {
			source.pointers[id] = append(source.pointers[id], &dto.SummaryPointer{ConvId: id, AudienceUid: uid, MsgSeq: row.PersonalPreviewSeq, VisibleFromSeq: row.PersonalVisibleFromSeq, SrvTs: row.PersonalPreviewTime})
		}
	}
	if len(missing) > 0 {
		fresh, err := a.backfill(ctx, uid, missing, chatEpoch)
		if err != nil {
			return nil, err
		}
		for id, head := range fresh.heads {
			source.heads[id] = head
		}
		for id, read := range fresh.reads {
			source.reads[id] = read
		}
		for id, pointers := range fresh.pointers {
			source.pointers[id] = pointers
		}
	}
	return source, nil
}

func (a *ConversationActivity) backfill(ctx context.Context, uid uint64, ids []uint64, chatEpoch string) (*messageListSource, error) {
	source, err := a.source(ctx, uid, ids, chatEpoch)
	if err != nil {
		return nil, err
	}
	if err := a.public.UpsertBatch(ctx, publicActivity(source, ids)); err != nil {
		return nil, err
	}
	if err := a.personal.UpsertBatch(ctx, personalActivity(source, uid, ids)); err != nil {
		return nil, err
	}
	return source, nil
}
