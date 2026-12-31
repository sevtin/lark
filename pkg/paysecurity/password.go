package paysecurity

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"

	"golang.org/x/crypto/bcrypt"
	"gorm.io/gorm"

	"lark/domain/cache"
	"lark/domain/repo"
	"lark/pkg/constant"
)

const passwordLength = 6

var (
	ErrNotSet  = errors.New("payment password has not been set")
	ErrFormat  = errors.New("payment password must contain six ASCII digits")
	ErrChanged = errors.New("payment credential changed during verification")
)

type Proof struct {
	UID     uint64
	Version uint64
}

// Verifier只复用支付凭证验证；设置/修改和资金状态仍由所属业务编排。
type Verifier struct {
	records repo.WalletSecurityRepository
	guard   cache.PaymentGuard
}

func New(records repo.WalletSecurityRepository, guard cache.PaymentGuard) *Verifier {
	return &Verifier{records: records, guard: guard}
}

func Valid(password string) bool {
	if len(password) != passwordLength {
		return false
	}
	for _, digit := range []byte(password) {
		if digit < '0' || digit > '9' {
			return false
		}
	}
	return true
}

func Hash(password string) (string, error) {
	if !Valid(password) {
		return "", ErrFormat
	}
	hash, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
	return string(hash), err
}

func (v *Verifier) Verify(ctx context.Context, uid uint64, password string) (*Proof, error) {
	if !Valid(password) {
		return nil, ErrFormat
	}
	row, err := v.records.Get(ctx, uid)
	if err != nil {
		return nil, err
	}
	if row.PayPasswordHash == "" {
		return nil, ErrNotSet
	}
	var nonce [16]byte
	if _, err := rand.Read(nonce[:]); err != nil {
		return nil, fmt.Errorf("create payment verification lease: %w", err)
	}
	token := hex.EncodeToString(nonce[:])
	if err := v.guard.Begin(ctx, uid, row.PasswordVer, token); err != nil {
		return nil, err
	}
	err = bcrypt.CompareHashAndPassword([]byte(row.PayPasswordHash), []byte(password))
	if err != nil && !errors.Is(err, bcrypt.ErrMismatchedHashAndPassword) {
		return nil, fmt.Errorf("verify stored payment credential: %w", err)
	}
	if err := v.guard.Finish(ctx, uid, row.PasswordVer, token, err == nil); err != nil {
		return nil, err
	}
	return &Proof{UID: uid, Version: row.PasswordVer}, nil
}

func (v *Verifier) CheckTx(ctx context.Context, tx *gorm.DB, proof *Proof) error {
	if proof == nil {
		return ErrNotSet
	}
	row, err := v.records.LockSharedTx(ctx, tx, proof.UID)
	if err != nil {
		return err
	}
	if row.PayPasswordHash == "" || row.PasswordVer != proof.Version {
		return ErrChanged
	}
	return nil
}

// PrepareHash为首次设置做同用户验证配额控制，不把空凭证当作可验证密码。
func (v *Verifier) PrepareHash(ctx context.Context, uid uint64, version uint64, password string) (string, error) {
	if !Valid(password) {
		return "", ErrFormat
	}
	var nonce [16]byte
	if _, err := rand.Read(nonce[:]); err != nil {
		return "", err
	}
	token := hex.EncodeToString(nonce[:])
	if err := v.guard.Begin(ctx, uid, version, token); err != nil {
		return "", err
	}
	hash, err := Hash(password)
	if err != nil {
		return "", err
	}
	if err := v.guard.Finish(ctx, uid, version, token, true); err != nil {
		return "", err
	}
	return hash, nil
}

// Rejection只映射共用支付凭证拒绝，不吞掉Redis/数据库等执行故障。
func Rejection(err error) (int32, string, bool) {
	switch {
	case errors.Is(err, ErrFormat):
		return constant.WalletResultInvalid, "支付密码必须为6位数字", true
	case errors.Is(err, ErrNotSet):
		return constant.WalletResultPasswordRequired, "请先设置支付密码", true
	case errors.Is(err, cache.ErrPaymentPasswordIncorrect):
		return constant.WalletResultPasswordIncorrect, "支付密码错误", true
	case errors.Is(err, cache.ErrPaymentPasswordLocked):
		return constant.WalletResultPasswordLocked, "支付密码已锁定15分钟", true
	case errors.Is(err, cache.ErrPaymentVerificationBusy):
		return constant.WalletResultProcessing, "支付验证处理中，请稍后重试", true
	case errors.Is(err, ErrChanged):
		return constant.WalletResultConflict, "支付凭证已变化，请重新验证", true
	}
	return 0, "", false
}
