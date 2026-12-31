package service

import (
	"context"
	pb "lark/pkg/proto/pb_history"
)

func (s *historyService) PinnedList(ctx context.Context, req *pb.PinnedListReq) (*pb.PinnedListResp, error) {
	a, err := s.routing.ReadAccess(ctx, req.Uid, req.ConvId, req.ConvType)
	if err != nil {
		return nil, err
	}
	resp := &pb.PinnedListResp{Code: a.Code, Msg: a.Msg}
	if a.Code != 0 {
		return resp, nil
	}
	limit := pageLimit(req.Limit)
	pins, err := s.dependencies.Pins.List(ctx, req.ConvId, req.BeforeId, historyPageScanBudget+1)
	if err != nil {
		return nil, storageError("query pinned page", err)
	}
	data := &pb.PinnedListData{Items: make([]*pb.PinnedMessage, 0, limit)}
	position := 0
	for position < min(len(pins), historyPageScanBudget) && len(data.Items) < int(limit) {
		end := min(len(pins), historyPageScanBudget, position+int(limit)-len(data.Items))
		seqs := make([]uint64, end-position)
		for index, pin := range pins[position:end] {
			seqs[index] = pin.MsgSeq
		}
		messages, err := s.visibleMessages(ctx, a.Data, uint64(req.Uid), req.ConvId, seqs)
		if err != nil {
			return nil, storageError("query pinned messages", err)
		}
		for index, message := range messages {
			pin := pins[position+index]
			data.NextId = pin.PinId
			if message != nil {
				data.Items = append(data.Items, &pb.PinnedMessage{PinId: pin.PinId, PinnedTs: pin.PinnedTs, Message: message})
			}
		}
		position = end
	}
	data.HasMore = position < len(pins)
	resp.Data = data
	return resp, nil
}
