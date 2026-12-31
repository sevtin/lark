package service

import (
	"context"

	"lark/pkg/constant"
	pb "lark/pkg/proto/pb_wallet"
)

func (s *walletService) RechargeList(ctx context.Context, req *pb.RechargeListReq) (*pb.RechargeListResp, error) {
	resp := new(pb.RechargeListResp)
	if req.GetUid() <= 0 || (req.BeforeId == 0) != (req.BeforeTs == 0) {
		resp.Code = constant.WalletResultInvalid
		resp.Msg = "分页参数无效"
		return resp, nil
	}
	owner := uint64(req.Uid)
	limit := pageSize(req.Limit)
	rows, err := s.d.Orders.List(ctx, owner, req.BeforeTs, req.BeforeId, limit+1)
	if err != nil {
		return nil, storageFailure("list orders", err)
	}
	more := len(rows) > limit
	if more {
		rows = rows[:limit]
	}

	resp.Data = &pb.RechargeListData{Items: rows, HasMore: more}
	if more && len(rows) > 0 {
		last := rows[len(rows)-1]
		resp.Data.NextId = last.OrderId
		resp.Data.NextTs = last.CreatedTs
	}
	return resp, nil
}
