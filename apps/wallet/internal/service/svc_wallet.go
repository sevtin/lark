package service

import (
	"context"
	"errors"
	"fmt"
	"time"

	"go.uber.org/fx"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"gorm.io/gorm"

	"lark/apps/internal/funding"
	"lark/apps/wallet/internal/config"
	"lark/domain/cache"
	"lark/domain/repo"
	"lark/pkg/constant"
	"lark/pkg/fundingwire"
	"lark/pkg/paysecurity"
	dto "lark/pkg/proto/dto_wallet"
	mq "lark/pkg/proto/pb_mq"
	pb "lark/pkg/proto/pb_wallet"
	"lark/pkg/walletledger"
)

const (
	fundingValidity = 24 * time.Hour
	rechargeMaximum = 1000000
	defaultPageSize = 20
	maximumPageSize = 100
)

type WalletService interface {
	pb.WalletServiceServer
	pb.WalletMaintenanceServiceServer
}

type Dependencies struct {
	fx.In
	Recorder    *funding.Recorder
	Config      *config.Config
	DB          *gorm.DB
	Wallets     repo.WalletRepository
	Security    repo.WalletSecurityRepository
	Orders      repo.WalletOrderRepository
	Payments    repo.WalletPaymentRepository
	Withdrawals repo.WalletWithdrawalRepository
	Transfers   repo.WalletTransferRepository
	Flows       repo.WalletFlowRepository
	Outbox      repo.WalletOutboxRepository
	Ledger      *walletledger.Ledger
	Passwords   *paysecurity.Verifier
	Auth        *funding.Authorizer
	Expiry      cache.FundingExpiry
}

type walletService struct {
	pb.UnimplementedWalletServiceServer
	pb.UnimplementedWalletMaintenanceServiceServer
	d Dependencies
}

func NewWalletService(d Dependencies) WalletService { return &walletService{d: d} }

func storageFailure(operation string, err error) error {
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return status.FromContextError(err).Err()
	}
	return status.Errorf(codes.Internal, "%s: %v", operation, err)
}

func transferView(row *dto.WalletTransferState) *dto.TransferView {
	return &dto.TransferView{
		TransferId:        row.TransferId,
		SenderUid:         row.SenderUid,
		ReceiverUid:       row.ReceiverUid,
		ConvId:            row.ConvId,
		Amount:            row.Amount,
		Remark:            row.Remark,
		TransferStatus:    row.TransferStatus,
		CreatedTs:         row.CreatedTs,
		ExpiresTs:         row.ExpiresTs,
		ReceivedTs:        row.ReceivedTs,
		RefundType:        row.RefundType,
		RefundRequestedTs: row.RefundRequestedTs,
		RefundedTs:        row.RefundedTs,
	}
}

func transferResult(row *dto.WalletTransferState) *pb.MutationData {
	return &pb.MutationData{RequestState: constant.WalletRequestCommitted, BizId: row.TransferId, Amount: row.Amount, Status: row.TransferStatus, Transfer: transferView(row)}
}

func transferHash(req *pb.TransferReq) (string, error) {
	return walletledger.RequestHash(struct {
		ConvID      uint64
		ConvType    uint32
		ReceiverUID uint64
		Amount      uint64
		Remark      string
		Currency    string
	}{req.ConvId, req.ConvType, req.ReceiverUid, req.Amount, req.Remark, constant.WalletCurrency})
}

func amountHash(amount uint64) (string, error) {
	return walletledger.RequestHash(struct {
		Amount   uint64
		Currency string
	}{amount, constant.WalletCurrency})
}

func (s *walletService) original(ctx context.Context, kind uint32, id uint64) (*mq.MQFundingEvent, error) {
	row, err := s.d.Outbox.ByBusiness(ctx, kind, id)
	if err != nil {
		return nil, err
	}
	frame := new(mq.MQFundingEvent)
	if err := fundingwire.Decode(row.Payload, frame, "funding"); err != nil {
		return nil, fmt.Errorf("read immutable funding context: %w", err)
	}
	if err := fundingwire.Validate(frame); err != nil {
		return nil, err
	}
	if frame.EventId != row.EventId || frame.BizId != id || fundingwire.EventType(frame) != kind {
		return nil, errors.New("original funding context identity mismatch")
	}
	return frame, nil
}

func pageSize(limit uint32) int {
	if limit == 0 {
		return defaultPageSize
	}
	if limit > maximumPageSize {
		return maximumPageSize
	}
	return int(limit)
}

func decorateTransfer(view *dto.TransferView, uid uint64, now uint64) {
	view.ServerTs = now
	view.CanReceive = view.ReceiverUid == uid && view.TransferStatus == constant.TransferWaiting && now < view.ExpiresTs
	view.CanReturn = view.CanReceive
	view.ReturnProcessing = view.TransferStatus == constant.TransferReturning || view.TransferStatus == constant.TransferWaiting && now >= view.ExpiresTs
}
