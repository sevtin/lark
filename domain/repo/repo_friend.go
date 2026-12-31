package repo

import (
	"context"
	"fmt"

	"lark/domain/po"
	"lark/pkg/common/xmysql"
	dto "lark/pkg/proto/dto_friend"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

type FriendRepository interface {
	IsActive(ctx context.Context, uid uint64, friendUID uint64) (bool, error)
	ProfileAccess(ctx context.Context, uid uint64, friendUID uint64) (*dto.FriendDetail, error)
	FindSending(ctx context.Context, uid uint64, peers []uint64) ([]*dto.Friend, error)
	SendingRelation(ctx context.Context, senderUID uint64, receiverUID uint64) (mutual bool, remark string, err error)
	IsMutual(ctx context.Context, uid uint64, friendUID uint64) (bool, error)
	ChangesTx(ctx context.Context, tx *gorm.DB, uid uint64, afterVer uint64, afterUID uint64, full bool, limit int) ([]*dto.Friend, error)
	Get(ctx context.Context, uid uint64, friendUID uint64) (*dto.Friend, error)
	GetTx(ctx context.Context, tx *gorm.DB, uid uint64, friendUID uint64) (*dto.Friend, error)
	CreateTx(ctx context.Context, tx *gorm.DB, row *po.Friend) error
	UpdateTx(ctx context.Context, tx *gorm.DB, uid uint64, friendUID uint64, values map[string]any) error
}
type friendRepo struct{ db *gorm.DB }

func NewFriendRepository(db *gorm.DB) FriendRepository { return &friendRepo{db: db} }

func (r *friendRepo) IsActive(ctx context.Context, uid uint64, friendUID uint64) (bool, error) {
	var count int64
	if err := xmysql.UsePrimary(r.db).WithContext(ctx).Table("friend").Where("uid=? AND friend_uid=? AND deleted_ts=0", uid, friendUID).Count(&count).Error; err != nil {
		return false, fmt.Errorf("query active friendship: %w", err)
	}
	return count > 0, nil
}

// ProfileAccess 读取本人当前有效好友的公开详情入口，不使用从库或查询缓存授权。
func (r *friendRepo) ProfileAccess(ctx context.Context, uid uint64, friendUID uint64) (*dto.FriendDetail, error) {
	var row dto.FriendDetail
	if err := xmysql.UsePrimary(r.db).WithContext(ctx).Table("friend").Select("friend_uid,conv_id,remark").
		Where("uid=? AND friend_uid=? AND deleted_ts=0", uid, friendUID).Take(&row).Error; err != nil {
		return nil, fmt.Errorf("read owned friend profile access: %w", err)
	}
	return &row, nil
}

// IsMutual 实时核对两条有效关系，不使用公开查询缓存。
func (r *friendRepo) IsMutual(ctx context.Context, uid uint64, friendUID uint64) (bool, error) {
	var count int64
	if err := xmysql.UsePrimary(r.db).WithContext(ctx).Table("friend").Where("deleted_ts=0").
		Where("(uid=? AND friend_uid=?) OR (uid=? AND friend_uid=?)", uid, friendUID, friendUID, uid).
		Count(&count).Error; err != nil {
		return false, fmt.Errorf("query mutual friendship: %w", err)
	}
	return count == 2, nil
}
func (r *friendRepo) Get(ctx context.Context, uid uint64, friendUID uint64) (*dto.Friend, error) {
	var data dto.Friend
	if err := r.db.WithContext(ctx).Table("friend").Select("relation_id,uid,friend_uid,conv_id,remark,source,ver,created_ts,updated_ts,deleted_ts").Where("uid=? AND friend_uid=?", uid, friendUID).Take(&data).Error; err != nil {
		return nil, fmt.Errorf("get friend: %w", err)
	}
	return &data, nil
}
func (r *friendRepo) GetTx(ctx context.Context, tx *gorm.DB, uid uint64, friendUID uint64) (*dto.Friend, error) {
	if tx == nil {
		return nil, fmt.Errorf("lock friend: %w", xmysql.ErrNoTransaction)
	}
	var data dto.Friend
	if err := tx.WithContext(ctx).Table("friend").Select("conv_id,remark,deleted_ts").Clauses(clause.Locking{Strength: "UPDATE"}).Where("uid=? AND friend_uid=?", uid, friendUID).Take(&data).Error; err != nil {
		return nil, fmt.Errorf("lock friend: %w", err)
	}
	return &data, nil
}
func (r *friendRepo) CreateTx(ctx context.Context, tx *gorm.DB, row *po.Friend) error {
	if tx == nil {
		return fmt.Errorf("create friend: %w", xmysql.ErrNoTransaction)
	}
	if err := tx.WithContext(ctx).Create(row).Error; err != nil {
		return fmt.Errorf("create friend: %w", err)
	}
	return nil
}
func (r *friendRepo) UpdateTx(ctx context.Context, tx *gorm.DB, uid uint64, friendUID uint64, values map[string]any) error {
	if tx == nil {
		return fmt.Errorf("update friend: %w", xmysql.ErrNoTransaction)
	}
	if err := tx.WithContext(ctx).Table("friend").Where("uid=? AND friend_uid=?", uid, friendUID).Updates(values).Error; err != nil {
		return fmt.Errorf("update friend: %w", err)
	}
	return nil
}

func (r *friendRepo) ChangesTx(ctx context.Context, tx *gorm.DB, uid uint64, afterVer uint64, afterUID uint64, full bool, limit int) ([]*dto.Friend, error) {
	if tx == nil {
		return nil, xmysql.ErrNoTransaction
	}
	var rows []*dto.Friend
	q := tx.WithContext(ctx).Table("friend").Select("relation_id,uid,friend_uid,conv_id,remark,source,ver,created_ts,updated_ts,deleted_ts").Where("uid=?", uid)
	if full {
		q = q.Where("deleted_ts=0 AND (ver>? OR (ver=? AND friend_uid>?))", afterVer, afterVer, afterUID)
	} else {
		q = q.Where("ver>? OR (ver=? AND friend_uid>?)", afterVer, afterVer, afterUID)
	}
	if err := q.Order("ver,friend_uid").Limit(limit + 1).Find(&rows).Error; err != nil {
		return nil, fmt.Errorf("query friend changes: %w", err)
	}
	return rows, nil
}

// SendingRelation 用同一次查询校验双向关系，只返回接收方给发送方的备注。
func (r *friendRepo) SendingRelation(ctx context.Context, senderUID uint64, receiverUID uint64) (bool, string, error) {
	var row struct {
		Total  int
		Remark string
	}
	err := xmysql.UsePrimary(r.db).WithContext(ctx).Table("friend").
		Select("COUNT(*) AS total, MAX(CASE WHEN uid=? THEN remark ELSE '' END) AS remark", receiverUID).
		Where("deleted_ts=0").
		Where("(uid=? AND friend_uid=?) OR (uid=? AND friend_uid=?)", senderUID, receiverUID, receiverUID, senderUID).
		Take(&row).Error
	if err != nil {
		return false, "", fmt.Errorf("query sending friendship: %w", err)
	}
	if row.Total != 2 {
		return false, "", nil
	}
	return true, row.Remark, nil
}

// FindSending 同批读取双向有效好友及接收方备注；不查询公开资料或使用查询缓存。
func (r *friendRepo) FindSending(ctx context.Context, uid uint64, peers []uint64) ([]*dto.Friend, error) {
	rows := make([]*dto.Friend, 0)
	if len(peers) == 0 {
		return rows, nil
	}
	if err := xmysql.UsePrimary(r.db).WithContext(ctx).Table("friend").Select("uid,friend_uid,remark").Where("deleted_ts=0 AND ((uid=? AND friend_uid IN ?) OR (friend_uid=? AND uid IN ?))", uid, peers, uid, peers).Find(&rows).Error; err != nil {
		return nil, fmt.Errorf("batch query sending friendships: %w", err)
	}
	return rows, nil
}
