package repo

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/go-sql-driver/mysql"
	"gorm.io/gorm"

	"lark/domain/po"
	"lark/pkg/common/xmysql"
)

type MessageUserDeleteRepository interface {
	DeletedUsersTx(ctx context.Context, tx *gorm.DB, convID uint64, seq uint64) ([]uint64, error)
	FindDeleted(ctx context.Context, convID uint64, uid uint64, seqs []uint64) ([]uint64, error)
	CreateTx(ctx context.Context, tx *gorm.DB, data *po.MessageUserDelete) (bool, error)
	Exists(ctx context.Context, convID uint64, msgSeq uint64, uid uint64) (bool, error)
}
type messageUserDeleteRepository struct{ db *gorm.DB }

func NewMessageUserDeleteRepository(db *gorm.DB) MessageUserDeleteRepository {
	return &messageUserDeleteRepository{db: db}
}
func (r *messageUserDeleteRepository) DeletedUsersTx(ctx context.Context, tx *gorm.DB, convID uint64, seq uint64) ([]uint64, error) {
	if tx == nil {
		return nil, xmysql.ErrNoTransaction
	}
	var ids []uint64
	if err := tx.WithContext(ctx).Table("message_user_delete").Where("conv_id=? AND msg_seq=?", convID, seq).Pluck("uid", &ids).Error; err != nil {
		return nil, fmt.Errorf("read personal deletions for recall: %w", err)
	}
	return ids, nil
}

func (r *messageUserDeleteRepository) CreateTx(ctx context.Context, tx *gorm.DB, data *po.MessageUserDelete) (bool, error) {
	if tx == nil {
		return false, xmysql.ErrNoTransaction
	}
	err := tx.WithContext(ctx).Create(data).Error
	if err == nil {
		return true, nil
	}
	var duplicate *mysql.MySQLError
	if errors.As(err, &duplicate) && duplicate.Number == 1062 && strings.Contains(duplicate.Message, "PRIMARY") {
		return false, nil
	}
	return false, fmt.Errorf("create message_user_delete: %w", err)
}

func (r *messageUserDeleteRepository) Exists(ctx context.Context, convID uint64, msgSeq uint64, uid uint64) (bool, error) {
	var count int64
	err := xmysql.UsePrimary(r.db).WithContext(ctx).Table("message_user_delete").Where("conv_id=? AND msg_seq=? AND uid=?", convID, msgSeq, uid).Count(&count).Error
	if err != nil {
		return false, fmt.Errorf("query personal message deletion: %w", err)
	}
	return count > 0, nil
}

func (r *messageUserDeleteRepository) FindDeleted(ctx context.Context, convID uint64, uid uint64, seqs []uint64) ([]uint64, error) {
	var rows []uint64
	if len(seqs) == 0 {
		return rows, nil
	}
	q := xmysql.UsePrimary(r.db).WithContext(ctx).Table("message_user_delete").Where("conv_id=? AND uid=?", convID, uid)
	// A dense candidate set is one exact index range, rather than N point ranges.
	// Sparse sets (including distant recall references) remain bounded point lookups.
	low, high := seqs[0], seqs[0]
	unique := make(map[uint64]struct{}, len(seqs))
	for _, seq := range seqs {
		low, high = min(low, seq), max(high, seq)
		unique[seq] = struct{}{}
	}
	if high-low == uint64(len(unique)-1) {
		q = q.Where("msg_seq BETWEEN ? AND ?", low, high)
	} else {
		q = q.Where("msg_seq IN ?", seqs)
	}
	if err := q.Pluck("msg_seq", &rows).Error; err != nil {
		return nil, fmt.Errorf("query batch personal message deletions: %w", err)
	}
	return rows, nil
}
