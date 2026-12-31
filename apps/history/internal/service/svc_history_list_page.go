package service

import (
	"context"
	"fmt"
	"log/slog"
	"time"

	"golang.org/x/sync/errgroup"
	"lark/domain/cache"

	"lark/pkg/constant"
	"lark/pkg/msgpolicy"
	dto "lark/pkg/proto/dto_msg"
	pb "lark/pkg/proto/pb_history"
	msg "lark/pkg/proto/pb_msg"
)

func (s *historyService) listPage(ctx context.Context, req *pb.ListReq, upper uint64, before *readSnapshot) (*pb.ListResp, error) {
	started := time.Now()
	access := before.access
	lower := before.position.HistoryLowerSeq
	resp := new(pb.ListResp)
	var err error
	forward := req.Direction == "forward"
	limit := int(pageLimit(req.Limit))
	var candidates *cache.HistoryCandidates
	data := &pb.ListData{Items: make([]*msg.Message, 0, limit)}
	loadCandidates := func(loadCtx context.Context) error {
		var err error
		candidates, err = s.dependencies.HistoryWindow.Page(loadCtx, before.version, req.Seq, lower, forward, limit)
		if err != nil {
			return storageError("query history candidates", err)
		}
		candidates = boundHistoryCandidates(candidates, upper, forward)
		return nil
	}
	if req.IncludePeerRead && access.ConvType == constant.ConversationTypePrivate && access.PrivateUidLow != access.PrivateUidHigh {
		peer := access.PrivateUidLow
		if peer == uint64(req.Uid) {
			peer = access.PrivateUidHigh
		}
		// The authorized peer watermark and first history page are independent reads.
		jobs, loadCtx := errgroup.WithContext(ctx)
		jobs.Go(func() error { return loadCandidates(loadCtx) })
		jobs.Go(func() error {
			seq, err := s.dependencies.Readers.ReadSeq(loadCtx, req.ConvId, peer)
			if err != nil {
				return storageError("query private peer read sequence", err)
			}
			seq = min(seq, before.version.MsgSeq)
			data.PeerReadSeq = &seq
			return nil
		})
		if err := jobs.Wait(); err != nil {
			return nil, err
		}
	} else if err := loadCandidates(ctx); err != nil {
		return nil, err
	}
	scanned, position := 0, 0
	var outsideRange, deleted, outsideAudience, authorized int
	visibilityBatchSize := limit
	for scanned < historyPageScanBudget && len(data.Items) < limit {
		if position == len(candidates.Items) {
			if !candidates.More {
				break
			}
			candidates, err = s.dependencies.HistoryWindow.Page(ctx, before.version, data.NextSeq, lower, forward, min(historyPageScanBudget-scanned, visibilityBatchSize))
			if err != nil {
				return nil, storageError("extend history candidates", err)
			}
			candidates = boundHistoryCandidates(candidates, upper, forward)
			position = 0
			if len(candidates.Items) == 0 {
				break
			}
		}
		// Start with only the remaining page capacity. Sparse pages grow the
		// visibility batch geometrically, while the scan and body budgets stay fixed.
		remaining := limit - len(data.Items)
		end := min(len(candidates.Items), position+min(historyPageScanBudget-scanned, visibilityBatchSize))
		visibility, err := s.batchVisibility(ctx, uint64(req.Uid), req.ConvId, access.ConvType, lower, before.hasDeletes, candidates.Items[position:end])
		if err != nil {
			return nil, storageError("query history visibility", err)
		}
		batchEnd := position
		wanted := make([]*dto.ListMessage, 0, remaining)
		for batchEnd < end && len(wanted) < remaining {
			row := candidates.Items[batchEnd]
			switch visibility[batchEnd-position] {
			case msgpolicy.HistoryOutsideRange:
				outsideRange++
			case msgpolicy.HistoryDeleted:
				deleted++
			case msgpolicy.HistoryOutsideAudience:
				outsideAudience++
			case msgpolicy.HistoryVisible:
				authorized++
				wanted = append(wanted, row)
			}
			batchEnd++
		}
		bodies, err := s.dependencies.MessageCache.GetBatch(ctx, candidates.Epoch, req.ConvId, wanted)
		if err != nil {
			return nil, storageError("query history bodies", err)
		}
		// 编辑导致版本变化时，复查已授权的缺失位置，避免游标跳过仍可见的消息。
		var missing []uint64
		for _, row := range wanted {
			if bodies[row.MsgSeq] == nil {
				missing = append(missing, row.MsgSeq)
			}
		}
		if len(missing) > 0 {
			fresh, err := s.visibleMessages(ctx, access, uint64(req.Uid), req.ConvId, missing)
			if err != nil {
				return nil, storageError("recheck changed history messages", err)
			}
			if bodies == nil {
				bodies = make(map[uint64]*msg.Message, len(missing))
			}
			for i, seq := range missing {
				bodies[seq] = fresh[i]
			}
		}
		for _, row := range wanted {
			body := bodies[row.MsgSeq]
			if body == nil {
				continue
			}
			if body.ConvId != req.ConvId || body.MsgSeq != row.MsgSeq {
				return nil, storageError("query history bodies", fmt.Errorf("message projection does not match request"))
			}
			if before.includesVersion(body.MsgSeq, body.ChangeSeq) {
				data.Items = append(data.Items, msgpolicy.ForViewer(body, uint64(req.Uid)))
			}
		}
		data.NextSeq = candidates.Items[batchEnd-1].MsgSeq
		scanned += batchEnd - position
		position = batchEnd
		visibilityBatchSize = min(historyPageScanBudget-scanned, max(limit-len(data.Items), visibilityBatchSize*2))
	}
	data.HasMore = position < len(candidates.Items) || candidates.More
	if slog.Default().Enabled(ctx, slog.LevelDebug) {
		slog.DebugContext(ctx, "history page scan",
			"forward", forward, "limit", limit, "scanned", scanned, "returned", len(data.Items),
			"outside_range", outsideRange, "deleted", deleted, "outside_audience", outsideAudience,
			"missing_body", authorized-len(data.Items), "has_more", data.HasMore, "duration", time.Since(started))
	}
	resp.Data = data
	return resp, nil
}
