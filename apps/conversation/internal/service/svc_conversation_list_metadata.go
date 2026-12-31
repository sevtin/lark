package service

import (
	"context"
	"fmt"
	"slices"

	pb "lark/pkg/proto/pb_history"
)

// 同时限制会话数及候选位置数；与history内部RPC的工作量上限一致。
const conversationPreviewBatchSize = 500

func (s *conversationService) previewMetadata(ctx context.Context, uid int64, views []*conversationSource) (map[uint64]*pb.MessageMetadataData, error) {
	out := make(map[uint64]*pb.MessageMetadataData, len(views))
	req := &pb.MessageMetadataBatchReq{Uid: uid}
	positions := 0
	flush := func() error {
		if len(req.Targets) == 0 {
			return nil
		}
		resp, err := s.query.History.MessageMetadataBatch(ctx, req)
		if err != nil {
			return err
		}
		if resp == nil || resp.Code != 0 || len(resp.GetData()) != len(req.Targets) {
			return fmt.Errorf("missing batch preview metadata response")
		}
		for i, entry := range resp.Data {
			if entry == nil || entry.ConvId != req.Targets[i].ConvId || entry.Data == nil {
				return fmt.Errorf("batch preview metadata does not match requested conversation")
			}
			requested := make(map[uint64]bool, len(req.Targets[i].Seqs))
			for _, seq := range req.Targets[i].Seqs {
				requested[seq] = true
			}
			for _, row := range entry.Data.Items {
				if row == nil || row.ConvId != entry.ConvId || !requested[row.MsgSeq] {
					return fmt.Errorf("batch preview metadata does not match requested position")
				}
				delete(requested, row.MsgSeq)
			}
			data := out[entry.ConvId]
			data.Items = append(data.Items, entry.Data.Items...)
			data.DeletedSeqs = append(data.DeletedSeqs, entry.Data.DeletedSeqs...)
			data.Audiences = append(data.Audiences, entry.Data.Audiences...)
		}
		req.Targets = nil
		positions = 0
		return nil
	}
	for _, v := range views {
		id := v.info.ConvId
		if out[id] != nil {
			continue
		}
		out[id] = &pb.MessageMetadataData{}
		seqs, _ := previewPositions(v)
		for chunk := range slices.Chunk(seqs, conversationPreviewBatchSize) {
			if positions+len(chunk) > conversationPreviewBatchSize {
				if err := flush(); err != nil {
					return nil, err
				}
			}
			req.Targets = append(req.Targets, &pb.MessageMetadataTarget{
				ConvId: id, ConvType: v.info.ConvType, Seqs: chunk,
				Lower: v.historyLower(), High: v.head.MsgSeq,
			})
			positions += len(chunk)
		}
	}
	if err := flush(); err != nil {
		return nil, err
	}
	return out, nil
}
