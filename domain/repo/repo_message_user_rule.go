package repo

import (
	"context"
	"fmt"

	"gorm.io/gorm"

	"lark/domain/po"
	"lark/pkg/common/xmysql"
	dto "lark/pkg/proto/dto_msg"
)

type MessageUserRuleRepository interface {
	FindAudience(ctx context.Context, convID uint64, uid uint64, seqs []uint64) ([]*dto.ListAudience, error)
	List(ctx context.Context, convID uint64, msgSeq uint64) ([]*po.MessageUserRule, error)
	UnreadTargetTx(ctx context.Context, tx *gorm.DB, convID uint64, msgSeq uint64, uid uint64) (inAudience bool, targeted bool, err error)
	ListTx(ctx context.Context, tx *gorm.DB, convID uint64, msgSeq uint64) ([]*po.MessageUserRule, error)
	CreateManyTx(ctx context.Context, tx *gorm.DB, rows []po.MessageUserRule) error
	Exists(ctx context.Context, convID uint64, msgSeq uint64, uid uint64) (bool, error)
}
type messageUserRuleRepository struct{ db *gorm.DB }

func NewMessageUserRuleRepository(db *gorm.DB) MessageUserRuleRepository {
	return &messageUserRuleRepository{db: db}
}
func (r *messageUserRuleRepository) CreateManyTx(ctx context.Context, tx *gorm.DB, rows []po.MessageUserRule) error {
	if tx == nil {
		return xmysql.ErrNoTransaction
	}
	if len(rows) == 0 {
		return nil
	}
	if err := tx.WithContext(ctx).Session(&gorm.Session{SkipDefaultTransaction: true}).CreateInBatches(&rows, messageWriteBatchSize).Error; err != nil {
		return fmt.Errorf("create message audience rules: %w", err)
	}
	return nil
}
func (r *messageUserRuleRepository) Exists(ctx context.Context, convID uint64, msgSeq uint64, uid uint64) (bool, error) {
	var count int64
	err := xmysql.UsePrimary(r.db).WithContext(ctx).Table("message_user_rule").Where("conv_id=? AND msg_seq=? AND uid=?", convID, msgSeq, uid).Count(&count).Error
	if err != nil {
		return false, fmt.Errorf("query message visibility rule: %w", err)
	}
	return count > 0, nil
}

func (r *messageUserRuleRepository) List(ctx context.Context, convID uint64, msgSeq uint64) ([]*po.MessageUserRule, error) {
	var data []*po.MessageUserRule
	// outbox 提交后立即按名单投递，复制延迟不能使目标成员丢失。
	if err := xmysql.UsePrimary(r.db).WithContext(ctx).Select("conv_id,msg_seq,uid,is_unread_target").Where("conv_id=? AND msg_seq=?", convID, msgSeq).Find(&data).Error; err != nil {
		return nil, fmt.Errorf("query message audience: %w", err)
	}
	return data, nil
}

func (r *messageUserRuleRepository) ListTx(ctx context.Context, tx *gorm.DB, convID uint64, msgSeq uint64) ([]*po.MessageUserRule, error) {
	if tx == nil {
		return nil, xmysql.ErrNoTransaction
	}
	var data []*po.MessageUserRule
	if err := tx.WithContext(ctx).Select("conv_id,msg_seq,uid,is_unread_target").Where("conv_id=? AND msg_seq=?", convID, msgSeq).Find(&data).Error; err != nil {
		return nil, fmt.Errorf("query message audience in transaction: %w", err)
	}
	return data, nil
}

func (r *messageUserRuleRepository) FindAudience(ctx context.Context, convID uint64, uid uint64, seqs []uint64) ([]*dto.ListAudience, error) {
	var rows []*dto.ListAudience
	if len(seqs) == 0 {
		return rows, nil
	}
	if err := xmysql.UsePrimary(r.db).WithContext(ctx).Table("message_user_rule").Select("msg_seq,is_unread_target").Where("conv_id=? AND uid=? AND msg_seq IN ?", convID, uid, seqs).Find(&rows).Error; err != nil {
		return nil, fmt.Errorf("query list message audience: %w", err)
	}
	return rows, nil
}

// UnreadTargetTx 区分不在名单和在名单但未指定计数两种情况。
func (r *messageUserRuleRepository) UnreadTargetTx(ctx context.Context, tx *gorm.DB, convID uint64, msgSeq uint64, uid uint64) (bool, bool, error) {
	if tx == nil {
		return false, false, xmysql.ErrNoTransaction
	}
	var target uint32
	result := tx.WithContext(ctx).Table("message_user_rule").Select("is_unread_target").
		Where("conv_id=? AND msg_seq=? AND uid=?", convID, msgSeq, uid).Scan(&target)
	if result.Error != nil {
		return false, false, fmt.Errorf("query personal unread target: %w", result.Error)
	}
	return result.RowsAffected > 0, target != 0, nil
}
