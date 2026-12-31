package walletledger

import (
	"context"
	"errors"
	"math"

	"gorm.io/gorm"

	"lark/domain/po"
	"lark/domain/repo"
	"lark/pkg/common/xmysql"
	"lark/pkg/common/xsnowflake"
	"lark/pkg/constant"
	dto "lark/pkg/proto/dto_wallet"
)

var (
	ErrInsufficient     = errors.New("insufficient available balance")
	ErrOverflow         = errors.New("wallet amount exceeds signed integer range")
	ErrWalletRestricted = errors.New("wallet state does not allow this operation")
	ErrInvalidAmount    = errors.New("funding amount must be positive")
)

// Ledger复用余额与流水规则；外部事务由所属业务入口管理。
type Ledger struct {
	wallets repo.WalletRepository
	flows   repo.WalletFlowRepository
}

func New(wallets repo.WalletRepository, flows repo.WalletFlowRepository) *Ledger {
	return &Ledger{wallets: wallets, flows: flows}
}

// DebitTx要求wallet由调用方通过同一tx锁定。状态CAS及流水唯一键继续兜底。
func (l *Ledger) DebitTx(ctx context.Context, tx *gorm.DB, wallet *dto.WalletState, amount uint64, bizType uint32, bizID uint64, now uint64) error {
	if tx == nil {
		return xmysql.ErrNoTransaction
	}
	if amount == 0 {
		return ErrInvalidAmount
	}
	if wallet.Status != constant.WalletNormal {
		return ErrWalletRestricted
	}
	if wallet.Balance > math.MaxInt64 || wallet.FrozenAmount > math.MaxInt64-wallet.Balance || amount > math.MaxInt64 {
		return ErrOverflow
	}
	if wallet.Balance < amount {
		return ErrInsufficient
	}
	before := wallet.Balance
	after := before - amount
	if err := l.wallets.StoreBalanceTx(ctx, tx, wallet.WalletId, wallet.Ver, after, wallet.FrozenAmount, now); err != nil {
		return err
	}
	if err := l.flows.CreateTx(ctx, tx, &po.WalletFlow{
		FlowID: uint64(xsnowflake.NewSnowflakeID()), WalletID: wallet.WalletId,
		BizType: bizType, BizID: bizID, EntryType: constant.WalletEntryDebit,
		BalanceDelta: -int64(amount), BalanceBefore: before, BalanceAfter: after,
		FrozenBefore: wallet.FrozenAmount, FrozenAfter: wallet.FrozenAmount,
		WalletVer: wallet.Ver + 1, CreatedTs: now,
	}); err != nil {
		return err
	}
	wallet.Balance, wallet.Ver = after, wallet.Ver+1
	return nil
}

// CreditTx允许正常钱包及限制支出钱包收款；禁用钱包保留待办，不改付其他账户。
func (l *Ledger) CreditTx(ctx context.Context, tx *gorm.DB, wallet *dto.WalletState, amount uint64, bizType uint32, bizID uint64, now uint64) error {
	if tx == nil {
		return xmysql.ErrNoTransaction
	}
	if amount == 0 {
		return ErrInvalidAmount
	}
	if wallet.Status != constant.WalletNormal && wallet.Status != constant.WalletSpendLimited {
		return ErrWalletRestricted
	}
	if wallet.Balance > math.MaxInt64 || wallet.FrozenAmount > math.MaxInt64-wallet.Balance || amount > math.MaxInt64-wallet.Balance-wallet.FrozenAmount {
		return ErrOverflow
	}
	before := wallet.Balance
	after := before + amount
	if err := l.wallets.StoreBalanceTx(ctx, tx, wallet.WalletId, wallet.Ver, after, wallet.FrozenAmount, now); err != nil {
		return err
	}
	if err := l.flows.CreateTx(ctx, tx, &po.WalletFlow{
		FlowID: uint64(xsnowflake.NewSnowflakeID()), WalletID: wallet.WalletId,
		BizType: bizType, BizID: bizID, EntryType: constant.WalletEntryCredit,
		BalanceDelta: int64(amount), BalanceBefore: before, BalanceAfter: after,
		FrozenBefore: wallet.FrozenAmount, FrozenAfter: wallet.FrozenAmount,
		WalletVer: wallet.Ver + 1, CreatedTs: now,
	}); err != nil {
		return err
	}
	wallet.Balance, wallet.Ver = after, wallet.Ver+1
	return nil
}
