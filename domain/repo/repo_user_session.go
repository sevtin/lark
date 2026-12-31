package repo

import (
	"context"
	"errors"
	"fmt"

	"gorm.io/gorm"

	"lark/domain/po"
	"lark/pkg/common/xmysql"
	"lark/pkg/proto/dto_user"
)

type UserSessionRepository interface {
	CreateTx(ctx context.Context, tx *gorm.DB, session *po.UserSession) error
	FindRefresh(ctx context.Context, hash string, nowMillis int64) (*dto_user.SessionIdentity, error)
	RefreshStateTx(ctx context.Context, tx *gorm.DB, uid int64, id int64) (*dto_user.SessionRefreshState, error)
	DeviceTx(ctx context.Context, tx *gorm.DB, uid int64, platform uint32, id string) (*dto_user.SessionVersion, error)
	UpdateLoginTx(ctx context.Context, tx *gorm.DB, session *po.UserSession) error
	RefreshTx(ctx context.Context, tx *gorm.DB, session *po.UserSession) error
	RevokeTx(ctx context.Context, tx *gorm.DB, uid int64, sessionID int64, now int64, removed bool) error
	List(ctx context.Context, uid int64, nowMillis int64) ([]*dto_user.Device, error)
	RevokeAllTx(ctx context.Context, tx *gorm.DB, uid int64, now int64) error
}

type userSessionRepository struct {
	db *gorm.DB
}

func NewUserSessionRepository(db *gorm.DB) UserSessionRepository {
	return &userSessionRepository{db: db}
}

func (r *userSessionRepository) CreateTx(ctx context.Context, tx *gorm.DB, session *po.UserSession) error {
	if tx == nil {
		return fmt.Errorf("create user session requires a transaction: %w", xmysql.ErrNoTransaction)
	}

	err := tx.WithContext(ctx).Create(session).Error
	if err != nil {
		return fmt.Errorf("create user session: %w", err)
	}
	return nil
}

func (r *userSessionRepository) FindRefresh(ctx context.Context, hash string, nowMillis int64) (*dto_user.SessionIdentity, error) {
	result := new(dto_user.SessionIdentity)
	err := xmysql.UsePrimary(r.db).WithContext(ctx).Model(&po.UserSession{}).
		Select("uid", "session_id", "token_ver").
		Where("refresh_token_hash = ? AND deleted_ts = 0 AND revoked_ts = 0 AND expires_ts > ?", hash, nowMillis).
		Take(result).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, fmt.Errorf("find refresh session: %w: %w", ErrNotFound, err)
	}
	if err != nil {
		return nil, fmt.Errorf("find refresh session: %w", err)
	}
	return result, nil
}

func (r *userSessionRepository) RefreshStateTx(ctx context.Context, tx *gorm.DB, uid, id int64) (*dto_user.SessionRefreshState, error) {
	if tx == nil {
		return nil, fmt.Errorf("refreshstate user session requires a transaction: %w", xmysql.ErrNoTransaction)
	}

	result := new(dto_user.SessionRefreshState)
	err := tx.WithContext(ctx).Model(&po.UserSession{}).
		Select("token_ver", "refresh_token_hash", "expires_ts", "revoked_ts", "deleted_ts", "platform").
		Where("uid = ? AND session_id = ?", uid, id).Take(result).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, fmt.Errorf("query refresh state: %w: %w", ErrNotFound, err)
	}
	if err != nil {
		return nil, fmt.Errorf("query refresh state: %w", err)
	}
	return result, nil
}

func (r *userSessionRepository) DeviceTx(ctx context.Context, tx *gorm.DB, uid int64, platform uint32, id string) (*dto_user.SessionVersion, error) {
	if tx == nil {
		return nil, fmt.Errorf("device user session requires a transaction: %w", xmysql.ErrNoTransaction)
	}

	result := new(dto_user.SessionVersion)
	err := tx.WithContext(ctx).Model(&po.UserSession{}).
		Select("session_id", "token_ver").
		Where("uid = ? AND platform = ? AND device_id = ?", uid, platform, id).Take(result).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, fmt.Errorf("query device session version: %w: %w", ErrNotFound, err)
	}
	if err != nil {
		return nil, fmt.Errorf("query device session version: %w", err)
	}
	return result, nil
}

func (r *userSessionRepository) UpdateLoginTx(ctx context.Context, tx *gorm.DB, session *po.UserSession) error {
	if tx == nil {
		return fmt.Errorf("updatelogin user session requires a transaction: %w", xmysql.ErrNoTransaction)
	}

	err := tx.WithContext(ctx).Model(&po.UserSession{}).
		Where("uid = ? AND session_id = ?", session.UID, session.SessionID).
		Updates(map[string]any{
			"device_name":        session.DeviceName,
			"app_ver":            session.AppVer,
			"refresh_token_hash": session.RefreshTokenHash,
			"token_ver":          session.TokenVer,
			"expires_ts":         session.ExpiresTs,
			"revoked_ts":         0,
			"login_ip":           session.LoginIP,
			"login_ts":           session.LoginTs,
			"active_ts":          session.ActiveTs,
			"updated_ts":         session.UpdatedTs,
			"deleted_ts":         0,
		}).Error
	if err != nil {
		return fmt.Errorf("update login session: %w", err)
	}
	return nil
}

func (r *userSessionRepository) RefreshTx(ctx context.Context, tx *gorm.DB, session *po.UserSession) error {
	if tx == nil {
		return fmt.Errorf("refresh user session requires a transaction: %w", xmysql.ErrNoTransaction)
	}

	err := tx.WithContext(ctx).Model(&po.UserSession{}).
		Where("uid = ? AND session_id = ?", session.UID, session.SessionID).
		Updates(map[string]any{
			"refresh_token_hash": session.RefreshTokenHash,
			"token_ver":          session.TokenVer,
			"expires_ts":         session.ExpiresTs,
			"active_ts":          session.ActiveTs,
			"updated_ts":         session.UpdatedTs,
		}).Error
	if err != nil {
		return fmt.Errorf("rotate refresh session: %w", err)
	}
	return nil
}

func (r *userSessionRepository) RevokeTx(ctx context.Context, tx *gorm.DB, uid, sessionID, now int64, removed bool) error {
	if tx == nil {
		return fmt.Errorf("revoke user session requires a transaction: %w", xmysql.ErrNoTransaction)
	}

	values := map[string]any{
		"refresh_token_hash": nil,
		"token_ver":          gorm.Expr("token_ver + 1"),
		"revoked_ts":         now,
		"expires_ts":         0,
		"updated_ts":         now,
	}
	if removed {
		values["deleted_ts"] = now
	}
	result := tx.WithContext(ctx).Model(&po.UserSession{}).
		Where("uid = ? AND session_id = ?", uid, sessionID).Updates(values)
	if result.Error != nil {
		return fmt.Errorf("revoke device session: %w", result.Error)
	}
	if result.RowsAffected == 0 {
		return fmt.Errorf("revoke device session: %w", ErrNotFound)
	}
	return nil
}

func (r *userSessionRepository) List(ctx context.Context, uid int64, nowMillis int64) ([]*dto_user.Device, error) {
	list := make([]*dto_user.Device, 0)
	err := r.db.WithContext(ctx).Model(&po.UserSession{}).
		Select("session_id", "device_id", "platform", "device_name", "app_ver", "login_ip", "login_ts", "active_ts").
		Where("uid = ? AND deleted_ts = 0 AND revoked_ts = 0 AND expires_ts > ?", uid, nowMillis).
		Order("active_ts DESC, session_id DESC").Find(&list).Error
	if err != nil {
		return nil, fmt.Errorf("list user session: %w", err)
	}
	return list, nil
}

func (r *userSessionRepository) RevokeAllTx(ctx context.Context, tx *gorm.DB, uid, now int64) error {
	if tx == nil {
		return fmt.Errorf("revokeall user session requires a transaction: %w", xmysql.ErrNoTransaction)
	}

	err := tx.WithContext(ctx).Model(&po.UserSession{}).
		Where("uid = ?", uid).
		Updates(map[string]any{
			"refresh_token_hash": nil,
			"token_ver":          gorm.Expr("token_ver + 1"),
			"revoked_ts":         now,
			"expires_ts":         0,
			"updated_ts":         now,
		}).Error
	if err != nil {
		return fmt.Errorf("revoke all user sessions: %w", err)
	}
	return nil
}
