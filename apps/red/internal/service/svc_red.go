package service

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"slices"
	"time"

	"go.uber.org/fx"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"gorm.io/gorm"

	groupclient "lark/apps/group/client"
	"lark/apps/internal/funding"
	"lark/apps/red/internal/config"
	"lark/domain/cache"
	"lark/domain/repo"
	"lark/pkg/constant"
	"lark/pkg/fundingwire"
	"lark/pkg/paysecurity"
	dto "lark/pkg/proto/dto_red"
	mq "lark/pkg/proto/pb_mq"
	pb "lark/pkg/proto/pb_red"
	"lark/pkg/walletledger"
)

const (
	envelopeValidity      = 24 * time.Hour
	defaultWishing        = "恭喜发财"
	defaultPageSize       = 20
	maximumPageSize       = 100
	cacheMaintenanceBatch = 100
)

type RedService interface {
	pb.RedServiceServer
	pb.RedMaintenanceServiceServer
	MaintainCache(ctx context.Context) error
}

type Dependencies struct {
	fx.In
	Groups    groupclient.GroupClient
	Config    *config.Config
	DB        *gorm.DB
	Wallets   repo.WalletRepository
	Envelopes repo.RedEnvelopeRepository
	Shares    repo.RedEnvelopeShareRepository
	Receivers repo.RedEnvelopeReceiverRepository
	Claims    repo.RedEnvelopeClaimRepository
	Outbox    repo.WalletOutboxRepository
	Ledger    *walletledger.Ledger
	Passwords *paysecurity.Verifier
	Auth      *funding.Authorizer
	Recorder  *funding.Recorder
	Expiry    cache.FundingExpiry
	Cache     cache.EnvelopeClaims
}

type redService struct {
	pb.UnimplementedRedServiceServer
	pb.UnimplementedRedMaintenanceServiceServer
	random         io.Reader
	d              Dependencies
	cacheThrough   uint64
	cacheAfterTime uint64
	cacheAfterID   uint64
}

func NewRedService(d Dependencies) RedService { return &redService{d: d, random: rand.Reader} }
func storageFailure(operation string, err error) error {
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return status.FromContextError(err).Err()
	}
	return status.Errorf(codes.Internal, "%s: %v", operation, err)
}

func (s *redService) original(ctx context.Context, id uint64) (*mq.MQFundingEvent, error) {
	row, err := s.d.Outbox.ByBusiness(ctx, constant.WalletEventEnvelopePay, id)
	if err != nil {
		return nil, err
	}
	original := new(mq.MQFundingEvent)
	if err := fundingwire.Decode(row.Payload, original, "funding"); err != nil {
		return nil, fmt.Errorf("decode original envelope event: %w", err)
	}
	if err := fundingwire.Validate(original); err != nil {
		return nil, err
	}
	if original.BizId != id || original.EventId != row.EventId || fundingwire.EventType(original) != constant.WalletEventEnvelopePay {
		return nil, errors.New("original envelope event identity mismatch")
	}
	return original, nil
}

func envelopeView(row *dto.RedEnvelopeState) *dto.EnvelopeView {
	return &dto.EnvelopeView{
		EnvelopeId:      row.EnvelopeId,
		SenderUid:       row.SenderUid,
		ConvId:          row.ConvId,
		EnvelopeType:    row.EnvelopeType,
		ReceiverType:    row.ReceiverType,
		TotalCount:      row.TotalCount,
		Wishing:         row.Wishing,
		Status:          row.Status,
		PaidTs:          row.PaidTs,
		ExpiresTs:       row.ExpiresTs,
		TotalAmount:     row.TotalAmount,
		RemainingAmount: row.RemainingAmount,
		RemainingCount:  row.RemainingCount,
		RefundedAmount:  row.RefundedAmount,
		RefundedCount:   row.RefundedCount,
		FinishedTs:      row.FinishedTs,
		CreatedTs:       row.CreatedTs,
	}
}

func claimView(row *dto.RedEnvelopeClaimState) *dto.ClaimView {
	return &dto.ClaimView{ClaimId: row.ClaimId, EnvelopeId: row.EnvelopeId, ReceiverUid: row.ReceiverUid, Amount: row.Amount, ClaimedTs: row.ClaimedTs}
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

func normalizedWishing(value string) string {
	if value == "" {
		return defaultWishing
	}
	return value
}

func sendHash(req *pb.SendReq) (string, error) {
	receivers := append([]uint64{}, req.ReceiverUids...)
	slices.Sort(receivers)
	receivers = slices.Compact(receivers)
	return walletledger.RequestHash(struct {
		ConvID    uint64
		ConvType  uint32
		Amount    uint64
		Count     uint32
		Kind      uint32
		Scope     uint32
		Wishing   string
		Currency  string
		Receivers []uint64
	}{req.ConvId, req.ConvType, req.Amount, req.TotalCount, req.EnvelopeType, req.ReceiverType, normalizedWishing(req.Wishing), constant.WalletCurrency, receivers})
}
