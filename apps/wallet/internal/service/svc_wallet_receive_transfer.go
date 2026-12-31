package service

import (
	"context"
	"errors"

	"gorm.io/gorm"

	"lark/apps/internal/funding"
	"lark/pkg/common/xmysql"
	"lark/pkg/common/xsnowflake"
	"lark/pkg/constant"
	"lark/pkg/fundingwire"
	msg "lark/pkg/proto/pb_msg"
	pb "lark/pkg/proto/pb_wallet"
	"lark/pkg/walletledger"
)

func (s *walletService) ReceiveTransfer(ctx context.Context, req *pb.ReceiveTransferReq) (*pb.ReceiveTransferResp, error) {
	resp := new(pb.ReceiveTransferResp)
	if req.GetUid() <= 0 || req.TransferId == 0 {
		resp.Code = constant.WalletResultInvalid
		resp.Msg = "收款参数无效"
		return resp, nil
	}
	prior, err := s.d.Transfers.Get(ctx, req.TransferId)
	if errors.Is(err, gorm.ErrRecordNotFound) {
		resp.Code = constant.WalletResultForbidden
		resp.Msg = "无权领取该转账"
		return resp, nil
	}
	if err != nil {
		return nil, storageFailure("read transfer", err)
	}
	if prior.ReceiverUid != uint64(req.Uid) {
		resp.Code = constant.WalletResultForbidden
		resp.Msg = "仅指定收款人可领取"
		return resp, nil
	}
	if prior.TransferStatus == constant.TransferReceived {
		resp.Data = transferResult(prior)
		return resp, nil
	}
	if prior.TransferStatus != constant.TransferWaiting {
		resp.Code = constant.WalletResultSettled
		resp.Msg = "该转账已进入退回流程"
		resp.Data = transferResult(prior)
		return resp, nil
	}
	original, err := s.original(ctx, constant.WalletEventTransferPay, req.TransferId)
	if err != nil {
		return nil, storageFailure("read transfer origin", err)
	}
	if err := s.d.Auth.ClaimAccess(ctx, req.Uid, original); err != nil {
		if errors.Is(err, funding.ErrPermission) {
			resp.Code = constant.WalletResultForbidden
			resp.Msg = "当前关系不允许新增收款"
			return resp, nil
		}
		if errors.Is(err, funding.ErrEpochChanged) {
			resp.Code = constant.WalletResultUnavailable
			resp.Msg = "消息数据代次变化，原单需核对"
			return resp, nil
		}
		return nil, storageFailure("authorize transfer receipt", err)
	}
	receiver, err := s.d.Wallets.ByOwner(ctx, uint64(req.Uid), constant.WalletCurrency)
	if errors.Is(err, gorm.ErrRecordNotFound) {
		resp.Code = constant.WalletResultNotInitialized
		resp.Msg = "收款钱包未初始化"
		return resp, nil
	}
	if err != nil {
		return nil, storageFailure("find receiving wallet", err)
	}
	tx, err := xmysql.BeginTx(ctx, s.d.DB)
	if err != nil {
		return nil, storageFailure("begin transfer receipt", err)
	}
	defer xmysql.Rollback(tx)
	row, err := s.d.Transfers.GetTx(ctx, tx, req.TransferId)
	if err != nil {
		return nil, storageFailure("lock transfer receipt", err)
	}
	if row.ReceiverUid != uint64(req.Uid) {
		resp.Code = constant.WalletResultForbidden
		resp.Msg = "指定收款人不匹配"
		return resp, nil
	}
	if row.TransferStatus == constant.TransferReceived {
		resp.Data = transferResult(row)
		return resp, nil
	}
	if row.TransferStatus != constant.TransferWaiting {
		resp.Code = constant.WalletResultSettled
		resp.Msg = "转账已进入退回流程"
		resp.Data = transferResult(row)
		return resp, nil
	}
	acceptedAt, err := xmysql.NowMillis(ctx, tx)
	if err != nil {
		return nil, storageFailure("check receipt deadline", err)
	}
	if acceptedAt >= row.ExpiresTs {
		resp.Code = constant.WalletResultExpired
		resp.Msg = "转账已到期，等待系统退回"
		return resp, nil
	}
	wallet, err := s.d.Wallets.GetTx(ctx, tx, receiver.WalletId)
	if err != nil {
		return nil, storageFailure("lock receiving wallet", err)
	}
	if wallet.Uid != row.ReceiverUid || wallet.Currency != constant.WalletCurrency || wallet.AssetType != constant.WalletAssetCurrency {
		resp.Code = constant.WalletResultForbidden
		resp.Msg = "收款钱包不匹配"
		return resp, nil
	}
	now, err := xmysql.NowMillis(ctx, tx)
	if err != nil {
		return nil, storageFailure("read receipt posting time", err)
	}
	if err := s.d.Ledger.CreditTx(ctx, tx, wallet, row.Amount, constant.WalletBizTransferReceive, row.TransferId, now); err != nil {
		if errors.Is(err, walletledger.ErrWalletRestricted) {
			resp.Code = constant.WalletResultForbidden
			resp.Msg = "收款钱包状态受限"
			return resp, nil
		}
		if errors.Is(err, walletledger.ErrOverflow) {
			resp.Code = constant.WalletResultOverflow
			resp.Msg = "收款余额超过上限"
			return resp, nil
		}
		return nil, storageFailure("credit transfer receipt", err)
	}
	if err := s.d.Transfers.UpdateTx(ctx, tx, row.TransferId, constant.TransferWaiting, map[string]any{"transfer_status": constant.TransferReceived, "receiver_wallet_id": wallet.WalletId, "received_ts": now, "updated_ts": now}); err != nil {
		return nil, storageFailure("complete transfer receipt", err)
	}
	eventID := uint64(xsnowflake.NewSnowflakeID())
	body := &msg.TransferReceivedMsg{
		EventId:     eventID,
		TransferId:  row.TransferId,
		SenderUid:   row.SenderUid,
		ReceiverUid: row.ReceiverUid,
		AssetType:   msg.WalletAssetType(constant.WalletAssetCurrency),
		Currency:    constant.WalletCurrency,
		Amount:      row.Amount,
		ReceivedTs:  now,
	}
	frame, err := fundingwire.New(eventID, row.TransferId, original.ServerEpoch, original.Conversation, body)
	if err != nil {
		return nil, storageFailure("construct transfer receipt", err)
	}
	if err := s.d.Recorder.MessageTx(ctx, tx, frame, now); err != nil {
		return nil, storageFailure("record transfer receipt", err)
	}
	if err := xmysql.Commit(tx); err != nil {
		return nil, storageFailure("commit receipt; query original transfer", err)
	}
	row.TransferStatus, row.ReceivedTs, row.ReceiverWalletId = constant.TransferReceived, now, wallet.WalletId
	resp.Data = transferResult(row)
	return resp, nil
}
