package service

import (
	"context"

	"lark/pkg/constant"
	pb "lark/pkg/proto/pb_wallet"
)

func (s *walletService) WithdrawalList(ctx context.Context, req *pb.WithdrawalListReq) (*pb.WithdrawalListResp, error) {
	resp := new(pb.WithdrawalListResp)
	if req.GetUid() <= 0 || (req.BeforeId == 0) != (req.BeforeTs == 0) {
		resp.Code = constant.WalletResultInvalid
		resp.Msg = "分页参数无效"
		return resp, nil
	}
	owner := uint64(req.Uid)
	limit := pageSize(req.Limit)
	rows, err := s.d.Withdrawals.List(ctx, owner, req.BeforeTs, req.BeforeId, limit+1)
	if err != nil {
		return nil, storageFailure("list withdrawals", err)
	}
	more := len(rows) > limit
	if more {
		rows = rows[:limit]
	}

	resp.Data = &pb.WithdrawalListData{Items: rows, HasMore: more}
	if more && len(rows) > 0 {
		last := rows[len(rows)-1]
		resp.Data.NextId = last.WithdrawalId
		resp.Data.NextTs = last.CreatedTs
	}
	return resp, nil
}
