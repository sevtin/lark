package service

import (
	"context"

	"lark/pkg/common/xmysql"
	"lark/pkg/constant"
	pb "lark/pkg/proto/pb_wallet"
)

func (s *walletService) TransferList(ctx context.Context, req *pb.TransferListReq) (*pb.TransferListResp, error) {
	resp := new(pb.TransferListResp)
	if req.GetUid() <= 0 || (req.BeforeId == 0) != (req.BeforeTs == 0) {
		resp.Code = constant.WalletResultInvalid
		resp.Msg = "分页参数无效"
		return resp, nil
	}
	owner := uint64(req.Uid)
	limit := pageSize(req.Limit)
	rows, err := s.d.Transfers.List(ctx, owner, req.BeforeTs, req.BeforeId, limit+1)
	if err != nil {
		return nil, storageFailure("list transfers", err)
	}
	more := len(rows) > limit
	if more {
		rows = rows[:limit]
	}
	now, err := xmysql.NowMillis(ctx, xmysql.UsePrimary(s.d.DB))
	if err != nil {
		return nil, storageFailure("read transfer list time", err)
	}
	for _, row := range rows {
		decorateTransfer(row, uint64(req.Uid), now)
	}
	resp.Data = &pb.TransferListData{Items: rows, HasMore: more}
	if more && len(rows) > 0 {
		last := rows[len(rows)-1]
		resp.Data.NextId = last.TransferId
		resp.Data.NextTs = last.CreatedTs
	}
	return resp, nil
}
