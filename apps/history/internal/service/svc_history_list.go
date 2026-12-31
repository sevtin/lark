package service

import (
	"context"
	"google.golang.org/protobuf/proto"
	"lark/domain/cache"
	"lark/pkg/constant"
	"lark/pkg/messagesync"
	pb "lark/pkg/proto/pb_history"
	"math"
)

// List 每个请求校验一次权限，发布分页结果前复查消息水位。
func (s *historyService) List(ctx context.Context, req *pb.ListReq) (*pb.ListResp, error) {
	var cursor *messagesync.Checkpoint
	if req.Cursor != "" {
		var err error
		cursor, err = s.dependencies.Tokens.Decode(req.Cursor, "history", req.Uid, req.ConvId)
		if err != nil {
			return &pb.ListResp{Code: constant.MSG_RESULT_SYNC_INVALID, Msg: "历史游标无效或已过期"}, nil
		}
	}
	before, code, message, err := s.readPosition(ctx, req.Uid, req.ConvId, req.ConvType, listPosition)
	if err != nil || code != 0 {
		return &pb.ListResp{Code: code, Msg: message}, err
	}
	p := before.position
	if req.AccessFingerprint != "" && req.AccessFingerprint != p.AccessFingerprint || cursor != nil && (cursor.Epoch != p.ServerEpoch || cursor.Fingerprint != p.AccessFingerprint || cursor.Lower != p.HistoryLowerSeq) {
		return &pb.ListResp{Code: constant.MSG_RESULT_ACCESS_CHANGED, Msg: "历史读取权限已变化"}, nil
	}
	request := proto.Clone(req).(*pb.ListReq)
	upper := p.CurrentMsgSeq
	if cursor != nil {
		if cursor.Upper > upper {
			return &pb.ListResp{Code: constant.MSG_RESULT_SYNC_INVALID, Msg: "历史游标水位已失效"}, nil
		}
		upper, request.Seq = cursor.Upper, cursor.After
		request.Direction = "backward"
		if cursor.Forward {
			request.Direction = "forward"
		}
	}
	// 首次倒序读取保留零游标，允许缓存构建近期窗口。续页仍受原始上界限制。
	if request.Direction != "forward" && upper < math.MaxUint64 && (request.Seq > upper+1 || cursor != nil && request.Seq == 0) {
		request.Seq = upper + 1
	}
	page, err := s.listPage(ctx, request, upper, before)
	if err != nil || page.Code != 0 {
		return page, err
	}
	if err := s.verifyPosition(ctx, before.version); err != nil {
		return nil, err
	}
	data := page.Data
	data.Position = p
	forward := request.Direction == "forward"
	lo, hi := p.HistoryLowerSeq, upper
	if forward {
		lo = max(lo, request.Seq)
		if lo < math.MaxUint64 {
			lo++
		}
		if data.HasMore {
			hi = data.NextSeq
		}
	} else {
		if lo < math.MaxUint64 {
			lo++
		}
		if request.Seq > 0 {
			hi = min(upper, request.Seq-1)
		}
		if data.HasMore {
			lo = max(lo, data.NextSeq)
		}
	}
	if lo <= hi && hi > p.HistoryLowerSeq {
		data.CoveredRange = &pb.CoveredRange{LowerSeq: lo, UpperSeq: hi}
	}
	if data.HasMore {
		next := s.checkpoint("history", req.Uid, req.ConvId, p)
		next.Lower, next.Upper, next.After, next.Forward = p.HistoryLowerSeq, upper, data.NextSeq, forward
		data.NextCursor, err = s.dependencies.Tokens.Encode(next)
		if err != nil {
			return nil, storageError("encode history cursor", err)
		}
	}
	if req.Cursor == "" && req.Seq == 0 && !forward {
		baseline := s.checkpoint("baseline", req.Uid, req.ConvId, p)
		baseline.After = p.ObservedEventSeq
		data.SyncToken, err = s.dependencies.Tokens.Encode(baseline)
		if err != nil {
			return nil, storageError("encode message baseline", err)
		}
	}
	return page, nil
}

func boundHistoryCandidates(page *cache.HistoryCandidates, upper uint64, forward bool) *cache.HistoryCandidates {
	items := page.Items[:0:0]
	more := page.More
	for _, row := range page.Items {
		if row.MsgSeq <= upper {
			items = append(items, row)
		}
		if forward && row.MsgSeq >= upper {
			more = false
		}
	}
	return &cache.HistoryCandidates{Epoch: page.Epoch, Items: items, More: more}
}
