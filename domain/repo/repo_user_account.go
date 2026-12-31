package repo

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/go-sql-driver/mysql"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"lark/domain/po"
	"lark/pkg/common/xmysql"
	"lark/pkg/proto/dto_user"
)

var (
	ErrNotFound = errors.New("record not found")
	ErrConflict = errors.New("phone or account_id already exists")
)

type UserAccountRepository interface {
	CountActive(ctx context.Context, uids []uint64) (int64, error)
	CreateTx(ctx context.Context, tx *gorm.DB, account *po.UserAccount) error
	Find(ctx context.Context, country string, phone string, accountID string) (*dto_user.UserID, error)
	LockTx(ctx context.Context, tx *gorm.DB, uid int64) error
	CredentialTx(ctx context.Context, tx *gorm.DB, uid int64) (*dto_user.UserCredential, error)
	PasswordTx(ctx context.Context, tx *gorm.DB, uid int64) (*dto_user.UserPassword, error)
	StateTx(ctx context.Context, tx *gorm.DB, uid int64) (*dto_user.UserAccountState, error)
	Identity(ctx context.Context, uid int64) (*dto_user.UserAccountIdentity, error)
	ProfileContact(ctx context.Context, uid int64) (*dto_user.UserAccountContact, error)
	SetAccountID(ctx context.Context, uid int64, accountID string, now int64) error
	SetAccountIDTx(ctx context.Context, tx *gorm.DB, uid int64, accountID string, now int64) error
	SetPasswordTx(ctx context.Context, tx *gorm.DB, uid int64, hash string, now int64) error
	DeleteTx(ctx context.Context, tx *gorm.DB, uid int64, now int64) error
}

type userAccountRepository struct {
	db *gorm.DB
}

func NewUserAccountRepository(db *gorm.DB) UserAccountRepository {
	return &userAccountRepository{db: db}
}

func (r *userAccountRepository) CreateTx(ctx context.Context, tx *gorm.DB, account *po.UserAccount) error {
	if tx == nil {
		return fmt.Errorf("create user account requires a transaction: %w", xmysql.ErrNoTransaction)
	}

	err := tx.WithContext(ctx).Create(account).Error
	var duplicate *mysql.MySQLError
	if errors.As(err, &duplicate) && duplicate.Number == 1062 {
		if strings.Contains(duplicate.Message, "uniq_phone") {
			return fmt.Errorf("create user account: phone already exists: %w: %w", ErrConflict, err)
		}
		if strings.Contains(duplicate.Message, "uniq_account_id") {
			return fmt.Errorf("create user account: account_id already exists: %w: %w", ErrConflict, err)
		}
	}
	if err != nil {
		return fmt.Errorf("create user account: %w", err)
	}
	return nil
}

func (r *userAccountRepository) Find(ctx context.Context, country, phone, accountID string) (*dto_user.UserID, error) {
	result := new(dto_user.UserID)
	query := xmysql.UsePrimary(r.db).WithContext(ctx).Model(&po.UserAccount{}).
		Select("uid").Where("deleted_ts = 0")
	if accountID != "" {
		query = query.Where("account_id = ?", accountID)
	} else {
		query = query.Where("country_code = ? AND phone = ?", country, phone)
	}
	err := query.Take(result).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, fmt.Errorf("find account identity: %w: %w", ErrNotFound, err)
	}
	if err != nil {
		return nil, fmt.Errorf("find account identity: %w", err)
	}
	return result, nil
}

// Lock serializes writes without fetching credentials or unrelated account data.
func (r *userAccountRepository) LockTx(ctx context.Context, tx *gorm.DB, uid int64) error {
	if tx == nil {
		return fmt.Errorf("lock user account requires a transaction: %w", xmysql.ErrNoTransaction)
	}

	result := new(dto_user.UserID)
	err := tx.WithContext(ctx).Model(&po.UserAccount{}).
		Select("uid").Clauses(clause.Locking{Strength: "UPDATE"}).
		Where("uid = ? AND deleted_ts = 0", uid).Take(result).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return fmt.Errorf("lock user account: %w: %w", ErrNotFound, err)
	}
	if err != nil {
		return fmt.Errorf("lock user account: %w", err)
	}
	return nil
}

func (r *userAccountRepository) CredentialTx(ctx context.Context, tx *gorm.DB, uid int64) (*dto_user.UserCredential, error) {
	if tx == nil {
		return nil, fmt.Errorf("credential user account requires a transaction: %w", xmysql.ErrNoTransaction)
	}

	result := new(dto_user.UserCredential)
	err := tx.WithContext(ctx).Model(&po.UserAccount{}).
		Select("password_hash", "user_status").
		Where("uid = ? AND deleted_ts = 0", uid).Take(result).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, fmt.Errorf("query login credentials: %w: %w", ErrNotFound, err)
	}
	if err != nil {
		return nil, fmt.Errorf("query login credentials: %w", err)
	}
	return result, nil
}

func (r *userAccountRepository) PasswordTx(ctx context.Context, tx *gorm.DB, uid int64) (*dto_user.UserPassword, error) {
	if tx == nil {
		return nil, fmt.Errorf("password user account requires a transaction: %w", xmysql.ErrNoTransaction)
	}

	result := new(dto_user.UserPassword)
	err := tx.WithContext(ctx).Model(&po.UserAccount{}).
		Select("password_hash").Where("uid = ? AND deleted_ts = 0", uid).Take(result).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, fmt.Errorf("query password hash: %w: %w", ErrNotFound, err)
	}
	if err != nil {
		return nil, fmt.Errorf("query password hash: %w", err)
	}
	return result, nil
}

func (r *userAccountRepository) StateTx(ctx context.Context, tx *gorm.DB, uid int64) (*dto_user.UserAccountState, error) {
	if tx == nil {
		return nil, fmt.Errorf("state user account requires a transaction: %w", xmysql.ErrNoTransaction)
	}

	result := new(dto_user.UserAccountState)
	err := tx.WithContext(ctx).Model(&po.UserAccount{}).
		Select("user_status").Where("uid = ? AND deleted_ts = 0", uid).Take(result).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, fmt.Errorf("query account status: %w: %w", ErrNotFound, err)
	}
	if err != nil {
		return nil, fmt.Errorf("query account status: %w", err)
	}
	return result, nil
}

func (r *userAccountRepository) Identity(ctx context.Context, uid int64) (*dto_user.UserAccountIdentity, error) {
	result := new(dto_user.UserAccountIdentity)
	err := r.db.WithContext(ctx).Model(&po.UserAccount{}).
		Select("account_id").Where("uid = ? AND deleted_ts = 0 AND user_status = 0", uid).Take(result).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, fmt.Errorf("query public account ID: %w: %w", ErrNotFound, err)
	}
	if err != nil {
		return nil, fmt.Errorf("query public account ID: %w", err)
	}
	return result, nil
}

// ProfileContact 仅提供组装本人资料所需字段，调用方负责本人身份判断及手机号脱敏。
func (r *userAccountRepository) ProfileContact(ctx context.Context, uid int64) (*dto_user.UserAccountContact, error) {
	result := new(dto_user.UserAccountContact)
	err := r.db.WithContext(ctx).Model(&po.UserAccount{}).
		Select("account_id", "country_code", "phone").
		Where("uid = ? AND deleted_ts = 0 AND user_status = 0", uid).Take(result).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, fmt.Errorf("query profile account contact: %w: %w", ErrNotFound, err)
	}
	if err != nil {
		return nil, fmt.Errorf("query profile account contact: %w", err)
	}
	return result, nil
}

func (r *userAccountRepository) SetAccountID(ctx context.Context, uid int64, accountID string, now int64) error {
	err := r.db.WithContext(ctx).Model(&po.UserAccount{}).
		Where("uid = ? AND deleted_ts = 0", uid).
		Updates(map[string]any{"account_id": accountID, "updated_ts": now}).Error
	var duplicate *mysql.MySQLError
	if errors.As(err, &duplicate) && duplicate.Number == 1062 {
		if strings.Contains(duplicate.Message, "uniq_account_id") {
			return fmt.Errorf("update account ID: account_id already exists: %w: %w", ErrConflict, err)
		}
	}
	if err != nil {
		return fmt.Errorf("update account ID: %w", err)
	}
	return nil
}

func (r *userAccountRepository) SetAccountIDTx(ctx context.Context, tx *gorm.DB, uid int64, accountID string, now int64) error {
	if tx == nil {
		return fmt.Errorf("setaccountid user account requires a transaction: %w", xmysql.ErrNoTransaction)
	}

	err := tx.WithContext(ctx).Model(&po.UserAccount{}).
		Where("uid = ? AND deleted_ts = 0", uid).
		Updates(map[string]any{"account_id": accountID, "updated_ts": now}).Error
	var duplicate *mysql.MySQLError
	if errors.As(err, &duplicate) && duplicate.Number == 1062 {
		if strings.Contains(duplicate.Message, "uniq_account_id") {
			return fmt.Errorf("update account ID: account_id already exists: %w: %w", ErrConflict, err)
		}
	}
	if err != nil {
		return fmt.Errorf("update account ID: %w", err)
	}
	return nil
}

func (r *userAccountRepository) SetPasswordTx(ctx context.Context, tx *gorm.DB, uid int64, hash string, now int64) error {
	if tx == nil {
		return fmt.Errorf("setpassword user account requires a transaction: %w", xmysql.ErrNoTransaction)
	}

	err := tx.WithContext(ctx).Model(&po.UserAccount{}).
		Where("uid = ? AND deleted_ts = 0", uid).
		Updates(map[string]any{"password_hash": hash, "updated_ts": now}).Error
	if err != nil {
		return fmt.Errorf("update password: %w", err)
	}
	return nil
}

func (r *userAccountRepository) DeleteTx(ctx context.Context, tx *gorm.DB, uid, now int64) error {
	if tx == nil {
		return fmt.Errorf("delete user account requires a transaction: %w", xmysql.ErrNoTransaction)
	}

	err := tx.WithContext(ctx).Model(&po.UserAccount{}).
		Where("uid = ? AND deleted_ts = 0", uid).
		Updates(map[string]any{"deleted_ts": now, "updated_ts": now}).Error
	if err != nil {
		return fmt.Errorf("delete user account: %w", err)
	}
	return nil
}

// CountActive reads only account existence; deleted accounts cannot be invited.
func (r *userAccountRepository) CountActive(ctx context.Context, uids []uint64) (int64, error) {
	if len(uids) == 0 {
		return 0, nil
	}
	var count int64
	if err := xmysql.UsePrimary(r.db).WithContext(ctx).
		Model(&po.UserAccount{}).
		Where("uid IN ? AND deleted_ts=0 AND user_status=0", uids).
		Count(&count).Error; err != nil {
		return 0, fmt.Errorf("count active user accounts: %w", err)
	}
	return count, nil
}
