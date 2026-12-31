package repo

import (
	"context"
	"fmt"
	"slices"

	"lark/domain/po"
	"lark/pkg/common/xmysql"
	"lark/pkg/common/xsnowflake"
	dto "lark/pkg/proto/dto_friend"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// userListStateBatchSize 限制列表版本批量维护时单条 SQL 涉及的用户数。
const userListStateBatchSize = 500

type UserListStateRepository interface {
	AdvanceManyTx(ctx context.Context, tx *gorm.DB, uids []uint64, listType uint32, now uint64) (map[uint64]uint64, error)
	LockTx(ctx context.Context, tx *gorm.DB, uid uint64, listType uint32, now uint64) (*dto.UserListState, error)
	AdvanceTx(ctx context.Context, tx *gorm.DB, uid uint64, listType uint32, now uint64) (uint64, error)
}
type userListStateRepo struct{ db *gorm.DB }

func NewUserListStateRepository(db *gorm.DB) UserListStateRepository {
	return &userListStateRepo{db: db}
}
func (r *userListStateRepo) LockTx(ctx context.Context, tx *gorm.DB, uid uint64, listType uint32, now uint64) (*dto.UserListState, error) {
	if tx == nil {
		return nil, xmysql.ErrNoTransaction
	}
	row := &po.UserListState{StateId: uint64(xsnowflake.NewSnowflakeID()), Uid: uid, ListType: listType, CreatedTs: now, UpdatedTs: now}
	if err := tx.WithContext(ctx).Clauses(clause.OnConflict{DoUpdates: clause.AssignmentColumns([]string{"uid"})}).Create(row).Error; err != nil {
		return nil, fmt.Errorf("initialize user list state: %w", err)
	}
	var data dto.UserListState
	if err := tx.WithContext(ctx).Table("user_list_state").Select("state_id,uid,list_type,ver,floor_ver,created_ts,updated_ts").Clauses(clause.Locking{Strength: "UPDATE"}).Where("uid=? AND list_type=?", uid, listType).Take(&data).Error; err != nil {
		return nil, fmt.Errorf("lock user list state: %w", err)
	}
	return &data, nil
}
func (r *userListStateRepo) AdvanceTx(ctx context.Context, tx *gorm.DB, uid uint64, listType uint32, now uint64) (uint64, error) {
	if tx == nil {
		return 0, xmysql.ErrNoTransaction
	}
	if err := tx.WithContext(ctx).Table("user_list_state").Where("uid=? AND list_type=?", uid, listType).Updates(map[string]any{"ver": gorm.Expr("ver+1"), "updated_ts": now}).Error; err != nil {
		return 0, fmt.Errorf("advance user list version: %w", err)
	}
	var ver uint64
	if err := tx.WithContext(ctx).Table("user_list_state").Select("ver").Where("uid=? AND list_type=?", uid, listType).Scan(&ver).Error; err != nil {
		return 0, fmt.Errorf("query advanced user list version: %w", err)
	}
	return ver, nil
}

// AdvanceManyTx initializes or advances each state atomically in UID order.
// The external transaction keeps these locks until the projections commit.
func (r *userListStateRepo) AdvanceManyTx(ctx context.Context, tx *gorm.DB, uids []uint64, listType uint32, now uint64) (map[uint64]uint64, error) {
	if tx == nil {
		return nil, fmt.Errorf("advance batch list states: %w", xmysql.ErrNoTransaction)
	}
	ids := slices.Clone(uids)
	slices.Sort(ids)
	ids = slices.Compact(ids)
	versions := make(map[uint64]uint64, len(ids))
	if len(ids) == 0 {
		return versions, nil
	}
	states := make([]*po.UserListState, len(ids))
	for i, uid := range ids {
		states[i] = &po.UserListState{StateId: uint64(xsnowflake.NewSnowflakeID()), Uid: uid, ListType: listType, Ver: 1, CreatedTs: now, UpdatedTs: now}
	}
	// One atomic statement owns both initialization and increment. A separate
	// range UPDATE could acquire locks through a different index than the upsert.
	updates := clause.AssignmentColumns([]string{"updated_ts"})
	updates = append(updates, clause.Assignment{
		Column: clause.Column{Name: "ver"},
		Value:  gorm.Expr("ver+1"),
	})
	if err := tx.WithContext(ctx).Clauses(clause.OnConflict{DoUpdates: updates}).CreateInBatches(states, userListStateBatchSize).Error; err != nil {
		return nil, fmt.Errorf("advance batch list states: %w", err)
	}
	for batch := range slices.Chunk(ids, userListStateBatchSize) {
		var rows []*dto.UserListState
		if err := tx.WithContext(ctx).Table("user_list_state").Select("uid,ver").Where("uid IN ? AND list_type=?", batch, listType).Find(&rows).Error; err != nil {
			return nil, fmt.Errorf("read batch list versions: %w", err)
		}
		for _, row := range rows {
			versions[row.Uid] = row.Ver
		}
	}
	return versions, nil
}
