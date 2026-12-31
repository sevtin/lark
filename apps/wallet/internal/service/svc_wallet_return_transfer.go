package service

import (
	"context"
	"errors"

	"gorm.io/gorm"

	"lark/apps/internal/funding"
	"lark/pkg/constant"
	pb "lark/pkg/proto/pb_wallet"
)

func (s *walletService) ReturnTransfer(ctx context.Context, req *pb.ReturnTransferReq) (*pb.ReturnTransferResp, error) {
	resp := new(pb.ReturnTransferResp)
	if req.GetUid() <= 0 || req.TransferId == 0 {
		resp.Code = constant.WalletResultInvalid
		resp.Msg = "退还参数无效"
		return resp, nil
	}
	prior, err := s.d.Transfers.Get(ctx, req.TransferId)
	if errors.Is(err, gorm.ErrRecordNotFound) {
		resp.Code = constant.WalletResultForbidden
		resp.Msg = "无权退还该转账"
		return resp, nil
	}
	if err != nil {
		return nil, storageFailure("read transfer for return", err)
	}
	if prior.ReceiverUid != uint64(req.Uid) {
		resp.Code = constant.WalletResultForbidden
		resp.Msg = "仅指定收款人可主动退还"
		return resp, nil
	}
	if prior.TransferStatus == constant.TransferReturned {
		resp.Data = transferResult(prior)
		return resp, nil
	}
	if prior.TransferStatus == constant.TransferReceived {
		resp.Code = constant.WalletResultSettled
		resp.Msg = "已领取的转账不能按原单退还"
		resp.Data = transferResult(prior)
		return resp, nil
	}
	if prior.TransferStatus == constant.TransferWaiting {
		original, err := s.original(ctx, constant.WalletEventTransferPay, req.TransferId)
		if err != nil {
			return nil, storageFailure("read active return context", err)
		}
		if err := s.d.Auth.ClaimAccess(ctx, req.Uid, original); err != nil {
			if errors.Is(err, funding.ErrPermission) {
				resp.Code = constant.WalletResultForbidden
				resp.Msg = "当前关系不允许主动操作"
				return resp, nil
			}
			return nil, storageFailure("authorize active transfer return", err)
		}
	}
	outcome, row, err := s.returnTransfer(ctx, req.TransferId, uint64(req.Uid), true)
	if errors.Is(err, errTransferExpired) {
		resp.Code = constant.WalletResultExpired
		resp.Msg = "转账已到期，等待系统退回"
		return resp, nil
	}
	if err != nil {
		return nil, storageFailure("return transfer; query original transfer", err)
	}
	if outcome == constant.ReturnContended {
		resp.Code = constant.WalletResultProcessing
		resp.Msg = "转账退回处理中"
		return resp, nil
	}
	if row != nil {
		resp.Data = transferResult(row)
	}
	if outcome == constant.ReturnSettled {
		resp.Code = constant.WalletResultSettled
		resp.Msg = "转账已领取"
	}
	return resp, nil
}
