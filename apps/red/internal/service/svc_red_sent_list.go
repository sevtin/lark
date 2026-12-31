package service

import (
	"context"

	"lark/pkg/constant"
	pb "lark/pkg/proto/pb_red"
)

func (s *redService) SentList(ctx context.Context, req *pb.SentListReq) (*pb.SentListResp, error) {
	resp := new(pb.SentListResp)
	if req.GetUid() <= 0 || (req.BeforeTs == 0) != (req.BeforeId == 0) {
		resp.Code, resp.Msg = constant.WalletResultInvalid, "分页参数无效"
		return resp, nil
	}
	limit := pageSize(req.Limit)
	rows, err := s.d.Envelopes.Sent(ctx, uint64(req.Uid), req.BeforeTs, req.BeforeId, limit+1)
	if err != nil {
		return nil, storageFailure("list sent envelopes", err)
	}
	data := &pb.SentListData{HasMore: len(rows) > limit}
	if data.HasMore {
		rows = rows[:limit]
	}
	data.Items = rows
	if len(rows) > 0 {
		last := rows[len(rows)-1]
		data.NextTs, data.NextId = last.CreatedTs, last.EnvelopeId
	}
	resp.Data = data
	return resp, nil
}
