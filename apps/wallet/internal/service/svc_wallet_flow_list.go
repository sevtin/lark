package service

import (
	"context"

	"lark/pkg/constant"
	pb "lark/pkg/proto/pb_wallet"
)

func (s *walletService) FlowList(ctx context.Context, req *pb.FlowListReq) (*pb.FlowListResp, error) {
	resp := new(pb.FlowListResp)
	if req.GetUid() <= 0 || (req.BeforeId == 0) != (req.BeforeTs == 0) {
		resp.Code = constant.WalletResultInvalid
		resp.Msg = "分页参数无效"
		return resp, nil
	}
	owner := uint64(req.Uid)
	wallet, err := s.d.Wallets.ByOwner(ctx, owner, constant.WalletCurrency)
	if err != nil {
		return nil, storageFailure("find flow wallet", err)
	}
	owner = wallet.WalletId
	limit := pageSize(req.Limit)
	rows, err := s.d.Flows.List(ctx, owner, req.BeforeTs, req.BeforeId, limit+1)
	if err != nil {
		return nil, storageFailure("list flows", err)
	}
	more := len(rows) > limit
	if more {
		rows = rows[:limit]
	}

	resp.Data = &pb.FlowListData{Items: rows, HasMore: more}
	if more && len(rows) > 0 {
		last := rows[len(rows)-1]
		resp.Data.NextId = last.FlowId
		resp.Data.NextTs = last.CreatedTs
	}
	return resp, nil
}
