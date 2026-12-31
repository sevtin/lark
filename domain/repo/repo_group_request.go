package repo

import (
	"context"
	"errors"
	"fmt"

	"lark/domain/po"
	"lark/pkg/common/xmysql"
	"lark/pkg/constant"
	dto "lark/pkg/proto/dto_group"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

type GroupRequestRepository interface {
	HasPending(ctx context.Context, convID uint64, uid uint64, now uint64) (bool, error)
	ListForApplicant(ctx context.Context, uid uint64, convID uint64, pending bool, afterID uint64, limit int, now uint64) ([]*dto.GroupRequest, error)
	ListForGroups(ctx context.Context, convIDs []uint64, pending bool, afterID uint64, limit int, now uint64) ([]*dto.GroupRequest, error)
	List(ctx context.Context, convID uint64, afterID uint64, limit int) ([]*dto.GroupRequest, error)
	PendingTx(ctx context.Context, tx *gorm.DB, convID uint64, uid uint64, now uint64) (*dto.GroupRequest, error)
	Get(ctx context.Context, convID uint64, requestID uint64) (*dto.GroupRequest, error)
	GetTx(ctx context.Context, tx *gorm.DB, convID uint64, requestID uint64) (*dto.GroupRequest, error)
	CreateTx(ctx context.Context, tx *gorm.DB, row *po.GroupRequest) error
	UpdateTx(ctx context.Context, tx *gorm.DB, convID uint64, requestID uint64, values map[string]any) error
}
type groupRequestRepo struct{ db *gorm.DB }

func NewGroupRequestRepository(db *gorm.DB) GroupRequestRepository { return &groupRequestRepo{db: db} }
func (r *groupRequestRepo) Get(ctx context.Context, convID uint64, requestID uint64) (*dto.GroupRequest, error) {
	var data dto.GroupRequest
	if err := r.db.WithContext(ctx).Table("group_request").Select("request_id,conv_id,applicant_uid,request_msg,status,handler_uid,handle_msg,handled_ts,expires_ts,created_ts,updated_ts,deleted_ts").Where("conv_id=? AND request_id=? AND deleted_ts=0", convID, requestID).Take(&data).Error; err != nil {
		return nil, fmt.Errorf("get group_request: %w", err)
	}
	return &data, nil
}
func (r *groupRequestRepo) GetTx(ctx context.Context, tx *gorm.DB, convID uint64, requestID uint64) (*dto.GroupRequest, error) {
	if tx == nil {
		return nil, fmt.Errorf("lock group_request: %w", xmysql.ErrNoTransaction)
	}
	var data dto.GroupRequest
	if err := tx.WithContext(ctx).Table("group_request").Select("applicant_uid,status,expires_ts").Clauses(clause.Locking{Strength: "UPDATE"}).Where("conv_id=? AND request_id=? AND deleted_ts=0", convID, requestID).Take(&data).Error; err != nil {
		return nil, fmt.Errorf("lock group_request: %w", err)
	}
	return &data, nil
}
func (r *groupRequestRepo) CreateTx(ctx context.Context, tx *gorm.DB, row *po.GroupRequest) error {
	if tx == nil {
		return fmt.Errorf("create group_request: %w", xmysql.ErrNoTransaction)
	}
	if err := tx.WithContext(ctx).Create(row).Error; err != nil {
		return fmt.Errorf("create group_request: %w", err)
	}
	return nil
}
func (r *groupRequestRepo) UpdateTx(ctx context.Context, tx *gorm.DB, convID uint64, requestID uint64, values map[string]any) error {
	if tx == nil {
		return fmt.Errorf("update group_request: %w", xmysql.ErrNoTransaction)
	}
	if err := tx.WithContext(ctx).Table("group_request").Where("conv_id=? AND request_id=? AND deleted_ts=0", convID, requestID).Where("status=?", constant.SocialRequestPending).Updates(values).Error; err != nil {
		return fmt.Errorf("update group_request: %w", err)
	}
	return nil
}

func (r *groupRequestRepo) List(ctx context.Context, convID uint64, afterID uint64, limit int) ([]*dto.GroupRequest, error) {
	var rows []*dto.GroupRequest
	if err := r.db.WithContext(ctx).Table("group_request").Select("request_id,conv_id,applicant_uid,request_msg,status,handler_uid,handle_msg,handled_ts,expires_ts,created_ts,updated_ts,deleted_ts").Where("conv_id=? AND request_id>? AND deleted_ts=0", convID, afterID).Order("request_id").Limit(limit + 1).Find(&rows).Error; err != nil {
		return nil, fmt.Errorf("list group requests: %w", err)
	}
	return rows, nil
}
func (r *groupRequestRepo) PendingTx(ctx context.Context, tx *gorm.DB, convID uint64, uid uint64, now uint64) (*dto.GroupRequest, error) {
	if tx == nil {
		return nil, xmysql.ErrNoTransaction
	}
	q := tx.WithContext(ctx).Table("group_request").Where("conv_id=? AND applicant_uid=? AND status=? AND deleted_ts=0", convID, uid, constant.SocialRequestPending)
	if err := q.Where("expires_ts>0 AND expires_ts<=?", now).Updates(map[string]any{"status": constant.SocialRequestExpired, "updated_ts": now, "handled_ts": now}).Error; err != nil {
		return nil, fmt.Errorf("expire group request: %w", err)
	}
	var row dto.GroupRequest
	err := tx.WithContext(ctx).Table("group_request").Select("request_id,conv_id,applicant_uid,request_msg,status,handler_uid,handle_msg,handled_ts,expires_ts,created_ts,updated_ts,deleted_ts").Where("conv_id=? AND applicant_uid=? AND status=? AND deleted_ts=0", convID, uid, constant.SocialRequestPending).Take(&row).Error
	if err != nil {
		return nil, fmt.Errorf("query pending group request: %w", err)
	}
	return &row, nil
}

func (r *groupRequestRepo) ListForApplicant(ctx context.Context, uid uint64, convID uint64, pending bool, afterID uint64, limit int, now uint64) ([]*dto.GroupRequest, error) {
	q := r.db.WithContext(ctx).Table("group_request").Where("applicant_uid=?", uid)
	if convID != 0 {
		q = q.Where("conv_id=?", convID)
	}
	return r.listRequests(q, pending, afterID, limit, now)
}

func (r *groupRequestRepo) ListForGroups(ctx context.Context, convIDs []uint64, pending bool, afterID uint64, limit int, now uint64) ([]*dto.GroupRequest, error) {
	if len(convIDs) == 0 {
		return []*dto.GroupRequest{}, nil
	}
	return r.listRequests(r.db.WithContext(ctx).Table("group_request").Where("conv_id IN ?", convIDs), pending, afterID, limit, now)
}

func (r *groupRequestRepo) listRequests(q *gorm.DB, pending bool, afterID uint64, limit int, now uint64) ([]*dto.GroupRequest, error) {
	q = q.Select("request_id,conv_id,applicant_uid,request_msg,status,handler_uid,handle_msg,handled_ts,expires_ts,created_ts,updated_ts,deleted_ts").Where("request_id>? AND deleted_ts=0", afterID)
	if pending {
		q = q.Where("status=? AND (expires_ts=0 OR expires_ts>?)", constant.SocialRequestPending, now)
	}
	var rows []*dto.GroupRequest
	if err := q.Order("request_id").Limit(limit + 1).Find(&rows).Error; err != nil {
		return nil, fmt.Errorf("list scoped group requests: %w", err)
	}
	return rows, nil
}

func (r *groupRequestRepo) HasPending(ctx context.Context, convID uint64, uid uint64, now uint64) (bool, error) {
	var row dto.GroupRequest
	err := r.db.WithContext(ctx).Table("group_request").
		Select("request_id").
		Where("conv_id=? AND applicant_uid=? AND status=? AND deleted_ts=0 AND (expires_ts=0 OR expires_ts>?)",
			convID, uid, constant.SocialRequestPending, now).
		Take(&row).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("query pending card application: %w", err)
	}
	return true, nil
}
