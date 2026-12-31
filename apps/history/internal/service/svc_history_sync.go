package service

import (
	"context"
	"math"

	"lark/pkg/constant"
	"lark/pkg/messagesync"
	pb "lark/pkg/proto/pb_history"
)

func (s *historyService) Sync(ctx context.Context, req *pb.SyncReq) (*pb.SyncResp, error) {
	baseline, err := s.dependencies.Tokens.Decode(req.SyncToken, "baseline", req.Uid, req.ConvId)
	if err != nil {
		return &pb.SyncResp{Code: constant.MSG_RESULT_SYNC_INVALID, Msg: "消息同步基线无效或已过期"}, nil
	}
	var saved *messagesync.Checkpoint
	if req.Cursor != "" {
		saved, err = s.dependencies.Tokens.Decode(req.Cursor, "changes", req.Uid, req.ConvId)
		if err != nil || saved.Epoch != baseline.Epoch || saved.Fingerprint != baseline.Fingerprint || saved.Lower != baseline.After {
			return &pb.SyncResp{Code: constant.MSG_RESULT_SYNC_INVALID, Msg: "消息续页凭证无效"}, nil
		}
	}
	before, code, message, err := s.readPosition(ctx, req.Uid, req.ConvId, req.ConvType, sharedPosition)
	if err != nil || code != 0 {
		return &pb.SyncResp{Code: code, Msg: message}, err
	}
	p := before.position
	if p.ServerEpoch != baseline.Epoch {
		return &pb.SyncResp{Code: constant.MSG_RESULT_EPOCH_CHANGED, Msg: "服务端数据代次已变化"}, nil
	}
	if p.AccessFingerprint != baseline.Fingerprint {
		return &pb.SyncResp{Code: constant.MSG_RESULT_ACCESS_CHANGED, Msg: "历史读取权限已变化"}, nil
	}
	cursor := s.checkpoint("changes", req.Uid, req.ConvId, p)
	cursor.After, cursor.Through, cursor.Lower = baseline.After, p.ObservedEventSeq, baseline.After
	cursor.Sequence = math.MaxUint64
	if saved != nil {
		cursor = *saved
	}
	if cursor.Through > p.ObservedEventSeq || cursor.After > cursor.Through {
		return &pb.SyncResp{Code: constant.MSG_RESULT_SYNC_INVALID, Msg: "消息水位已失效"}, nil
	}
	limit := int(pageLimit(req.Limit))
	rows, err := s.dependencies.Changes.Page(ctx, req.ConvId, uint64(req.Uid), cursor.After, cursor.Sequence, cursor.Through, limit+1)
	if err != nil {
		return nil, storageError("read message change positions", err)
	}
	data := &pb.SyncData{Position: p, HasMore: len(rows) > limit}
	rows = rows[:min(len(rows), limit)]
	seqs := make([]uint64, len(rows))
	for i, row := range rows {
		seqs[i] = row.MsgSeq
	}
	batch, err := s.messageStates(ctx, before, uint64(req.Uid), req.ConvId, seqs)
	if err != nil {
		return nil, storageError("read changed message states", err)
	}
	for i, state := range batch.items {
		// 新版本有独立的后续事件，本轮只推进原游标。个人删除仍需使关联撤回提示失效。
		if batch.deferred[i] && rows[i].OwnerUid == 0 {
			continue
		}
		if state.Availability == pb.MessageAvailability_MESSAGE_AVAILABILITY_UNAVAILABLE && rows[i].Created {
			continue
		}
		if state.Availability == pb.MessageAvailability_MESSAGE_AVAILABILITY_UNAVAILABLE || rows[i].OwnerUid != 0 {
			// A coarse range avoids revealing a hidden message's existence/position.
			// It also invalidates cached recall notices that depend on a deleted origin.
			if p.HistoryLowerSeq < p.CurrentMsgSeq {
				data.InvalidatedRange = &pb.CoveredRange{LowerSeq: p.HistoryLowerSeq + 1, UpperSeq: p.CurrentMsgSeq}
			}
		} else {
			data.Items = append(data.Items, state)
		}
	}
	if err := s.verifyPosition(ctx, before.version); err != nil {
		return nil, err
	}
	if data.HasMore {
		last := rows[len(rows)-1]
		cursor.After, cursor.Sequence = last.EventSeq, last.MsgSeq
		data.NextCursor, err = s.dependencies.Tokens.Encode(cursor)
	} else {
		next := s.checkpoint("baseline", req.Uid, req.ConvId, p)
		next.After = cursor.Through
		data.SyncToken, err = s.dependencies.Tokens.Encode(next)
	}
	if err != nil {
		return nil, storageError("encode message sync checkpoint", err)
	}
	return &pb.SyncResp{Data: data}, nil
}
