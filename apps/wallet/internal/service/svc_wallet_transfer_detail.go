package service

import (
	"context"
	"errors"

	"gorm.io/gorm"

	"lark/pkg/common/xmysql"
	"lark/pkg/constant"
	pb "lark/pkg/proto/pb_wallet"
)

func (s *walletService) TransferDetail(ctx context.Context, req *pb.TransferDetailReq) (*pb.TransferDetailResp, error) {
	resp := new(pb.TransferDetailResp)
	if req.GetUid() <= 0 || req.TransferId == 0 {
		resp.Code = constant.WalletResultInvalid
		resp.Msg = "转账查询参数无效"
		return resp, nil
	}
	row, err := s.d.Transfers.Get(ctx, req.TransferId)
	if errors.Is(err, gorm.ErrRecordNotFound) {
		resp.Code = constant.WalletResultForbidden
		resp.Msg = "无权查看该转账"
		return resp, nil
	}
	if err != nil {
		return nil, storageFailure("query transfer detail", err)
	}
	if row.SenderUid != uint64(req.Uid) && row.ReceiverUid != uint64(req.Uid) {
		resp.Code = constant.WalletResultForbidden
		resp.Msg = "无权查看该转账"
		return resp, nil
	}
	now, err := xmysql.NowMillis(ctx, xmysql.UsePrimary(s.d.DB))
	if err != nil {
		return nil, storageFailure("read transfer display time", err)
	}
	resp.Data = transferView(row)
	decorateTransfer(resp.Data, uint64(req.Uid), now)
	return resp, nil
}
