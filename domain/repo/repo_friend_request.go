package repo

import (
	"context"
	"fmt"

	"lark/domain/po"
	"lark/pkg/common/xmysql"
	"lark/pkg/constant"
	dto "lark/pkg/proto/dto_friend"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// friendRequestListColumns 是申请列表和待处理申请共同使用的展示字段。
const friendRequestListColumns = "request_id,sender_uid,receiver_uid,request_msg,source,status,handler_uid,handle_msg,handled_ts,expires_ts,created_ts,updated_ts,deleted_ts"

type FriendRequestRepository interface {
	ListPending(ctx context.Context, uid uint64, sent bool, afterID uint64, limit int, now uint64) ([]*dto.FriendRequest, error)
	List(ctx context.Context, uid uint64, sent bool, afterID uint64, limit int) ([]*dto.FriendRequest, error)
	PendingTx(ctx context.Context, tx *gorm.DB, low uint64, high uint64, now uint64) ([]*dto.FriendRequest, error)
	Get(ctx context.Context, requestID uint64) (*dto.FriendRequest, error)
	GetTx(ctx context.Context, tx *gorm.DB, requestID uint64) (*dto.FriendRequest, error)
	CreateTx(ctx context.Context, tx *gorm.DB, row *po.FriendRequest) error
	UpdateTx(ctx context.Context, tx *gorm.DB, requestID uint64, values map[string]any) error
}
type friendRequestRepo struct{ db *gorm.DB }

func NewFriendRequestRepository(db *gorm.DB) FriendRequestRepository {
	return &friendRequestRepo{db: db}
}
func (r *friendRequestRepo) Get(ctx context.Context, requestID uint64) (*dto.FriendRequest, error) {
	var data dto.FriendRequest
	if err := r.db.WithContext(ctx).Table("friend_request").Select("sender_uid,receiver_uid").Where("request_id=? AND deleted_ts=0", requestID).Take(&data).Error; err != nil {
		return nil, fmt.Errorf("get friend_request: %w", err)
	}
	return &data, nil
}
func (r *friendRequestRepo) GetTx(ctx context.Context, tx *gorm.DB, requestID uint64) (*dto.FriendRequest, error) {
	if tx == nil {
		return nil, fmt.Errorf("lock friend_request: %w", xmysql.ErrNoTransaction)
	}
	var data dto.FriendRequest
	if err := tx.WithContext(ctx).Table("friend_request").Select("request_id,sender_uid,receiver_uid,source,status,expires_ts").Clauses(clause.Locking{Strength: "UPDATE"}).Where("request_id=? AND deleted_ts=0", requestID).Take(&data).Error; err != nil {
		return nil, fmt.Errorf("lock friend_request: %w", err)
	}
	return &data, nil
}
func (r *friendRequestRepo) CreateTx(ctx context.Context, tx *gorm.DB, row *po.FriendRequest) error {
	if tx == nil {
		return fmt.Errorf("create friend_request: %w", xmysql.ErrNoTransaction)
	}
	if err := tx.WithContext(ctx).Create(row).Error; err != nil {
		return fmt.Errorf("create friend_request: %w", err)
	}
	return nil
}
func (r *friendRequestRepo) UpdateTx(ctx context.Context, tx *gorm.DB, requestID uint64, values map[string]any) error {
	if tx == nil {
		return fmt.Errorf("update friend_request: %w", xmysql.ErrNoTransaction)
	}
	if err := tx.WithContext(ctx).Table("friend_request").Where("request_id=? AND deleted_ts=0", requestID).Where("status=?", constant.SocialRequestPending).Updates(values).Error; err != nil {
		return fmt.Errorf("update friend_request: %w", err)
	}
	return nil
}

func (r *friendRequestRepo) List(ctx context.Context, uid uint64, sent bool, afterID uint64, limit int) ([]*dto.FriendRequest, error) {
	var rows []*dto.FriendRequest
	column := "receiver_uid"
	if sent {
		column = "sender_uid"
	}
	err := r.db.WithContext(ctx).Table("friend_request").Select(friendRequestListColumns).Where(column+"=? AND request_id>? AND deleted_ts=0", uid, afterID).Order("request_id").Limit(limit + 1).Find(&rows).Error
	if err != nil {
		return nil, fmt.Errorf("list friend requests: %w", err)
	}
	return rows, nil
}
func (r *friendRequestRepo) PendingTx(ctx context.Context, tx *gorm.DB, low uint64, high uint64, now uint64) ([]*dto.FriendRequest, error) {
	if tx == nil {
		return nil, xmysql.ErrNoTransaction
	}
	q := tx.WithContext(ctx).Table("friend_request").Where("((sender_uid=? AND receiver_uid=?) OR (sender_uid=? AND receiver_uid=?)) AND status=? AND deleted_ts=0", low, high, high, low, constant.SocialRequestPending)
	if err := q.Where("expires_ts>0 AND expires_ts<=?", now).Updates(map[string]any{"status": constant.SocialRequestExpired, "updated_ts": now, "handled_ts": now}).Error; err != nil {
		return nil, fmt.Errorf("expire friend requests: %w", err)
	}
	var rows []*dto.FriendRequest
	err := tx.WithContext(ctx).Table("friend_request").Select(friendRequestListColumns).Where("((sender_uid=? AND receiver_uid=?) OR (sender_uid=? AND receiver_uid=?)) AND status=? AND deleted_ts=0", low, high, high, low, constant.SocialRequestPending).Find(&rows).Error
	if err != nil {
		return nil, fmt.Errorf("query pending friend requests: %w", err)
	}
	return rows, nil
}

func (r *friendRequestRepo) ListPending(ctx context.Context, uid uint64, sent bool, afterID uint64, limit int, now uint64) ([]*dto.FriendRequest, error) {
	column := "receiver_uid"
	if sent {
		column = "sender_uid"
	}
	var rows []*dto.FriendRequest
	err := r.db.WithContext(ctx).Table("friend_request").Select(friendRequestListColumns).Where(column+"=? AND request_id>? AND deleted_ts=0 AND status=? AND (expires_ts=0 OR expires_ts>?)", uid, afterID, constant.SocialRequestPending, now).Order("request_id").Limit(limit + 1).Find(&rows).Error
	if err != nil {
		return nil, fmt.Errorf("list pending friend requests: %w", err)
	}
	return rows, nil
}
