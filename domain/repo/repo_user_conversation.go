package repo

import (
	"context"
	"fmt"
	"maps"

	"lark/domain/po"
	"lark/pkg/common/xmysql"
	dto "lark/pkg/proto/dto_group"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// userConversationWriteBatchSize 限制每批写入的个人会话记录数。
const userConversationWriteBatchSize = 500

const (
	userConversationListColumns = "uid,conv_id,conv_type,group_ver,removed_ts,remark,member_status,role,min_visible_seq,clear_seq,state_ver,unread_mark,mute_until_ts,folder_id,pinned_order,hidden_seq,deleted_ts"
	userConversationColumns     = "uid,conv_id,conv_type,group_ver,removed_ts,remark,member_status,role,min_visible_seq,clear_seq,state_ver,unread_mark,mute_until_ts,folder_id,pinned_order,hidden_seq,created_ts,updated_ts,deleted_ts"
)

type UserConversationRepository interface {
	FindProjectionSettings(ctx context.Context, uid uint64, convIDs []uint64) ([]*dto.ConversationListSettings, error)
	UpsertManyTx(ctx context.Context, tx *gorm.DB, rows []*po.UserConversation) error
	FindActiveIDs(ctx context.Context, uid uint64, ids []uint64) ([]uint64, error)
	SetStateTx(ctx context.Context, tx *gorm.DB, uid uint64, convID uint64, values map[string]any) (uint64, error)
	FindVersions(ctx context.Context, uid uint64, convIDs []uint64) ([]*dto.UserConversationVersion, error)
	ListIDs(ctx context.Context, uid uint64, afterID uint64, limit int) ([]uint64, error)
	FindListSettings(ctx context.Context, uid uint64, convIDs []uint64) ([]*dto.ConversationListSettings, error)
	ListSettings(ctx context.Context, uid uint64, convID uint64) (*dto.ConversationListSettings, error)
	SetState(ctx context.Context, uid uint64, convID uint64, values map[string]any) error
	Scan(ctx context.Context, uid uint64, afterID uint64, limit int) ([]*dto.UserConversation, error)
	ChangesTx(ctx context.Context, tx *gorm.DB, uid uint64, afterVer uint64, afterID uint64, full bool, limit int) ([]*dto.UserConversation, error)
	SetRemarkTx(ctx context.Context, tx *gorm.DB, uid uint64, convID uint64, remark string, now uint64) error
	Get(ctx context.Context, uid uint64, convID uint64) (*dto.UserConversation, error)
	GetTx(ctx context.Context, tx *gorm.DB, uid uint64, convID uint64) (*dto.UserConversation, error)
	CreateTx(ctx context.Context, tx *gorm.DB, row *po.UserConversation) error
	UpdateTx(ctx context.Context, tx *gorm.DB, uid uint64, convID uint64, values map[string]any) error
}

type userConversationRepo struct{ db *gorm.DB }

func NewUserConversationRepository(db *gorm.DB) UserConversationRepository {
	return &userConversationRepo{db: db}
}
func (r *userConversationRepo) ListSettings(ctx context.Context, uid uint64, convID uint64) (*dto.ConversationListSettings, error) {
	var data dto.ConversationListSettings
	if err := r.db.WithContext(ctx).Table("user_conversation").Select(userConversationListColumns).Where("uid=? AND conv_id=?", uid, convID).Take(&data).Error; err != nil {
		return nil, fmt.Errorf("query conversation list settings: %w", err)
	}
	return &data, nil
}

func (r *userConversationRepo) Get(ctx context.Context, uid uint64, convID uint64) (*dto.UserConversation, error) {
	var data dto.UserConversation
	if err := r.db.WithContext(ctx).Table("user_conversation").Select(userConversationColumns).Where("uid=? AND conv_id=?", uid, convID).Take(&data).Error; err != nil {
		return nil, fmt.Errorf("get user_conversation: %w", err)
	}
	return &data, nil
}
func (r *userConversationRepo) GetTx(ctx context.Context, tx *gorm.DB, uid uint64, convID uint64) (*dto.UserConversation, error) {
	if tx == nil {
		return nil, fmt.Errorf("lock user_conversation: %w", xmysql.ErrNoTransaction)
	}
	var data dto.UserConversation
	if err := tx.WithContext(ctx).Table("user_conversation").Select(userConversationColumns).Clauses(clause.Locking{Strength: "UPDATE"}).Where("uid=? AND conv_id=?", uid, convID).Take(&data).Error; err != nil {
		return nil, fmt.Errorf("lock user_conversation: %w", err)
	}
	return &data, nil
}
func (r *userConversationRepo) CreateTx(ctx context.Context, tx *gorm.DB, row *po.UserConversation) error {
	if tx == nil {
		return fmt.Errorf("create user_conversation: %w", xmysql.ErrNoTransaction)
	}
	if err := tx.WithContext(ctx).Create(row).Error; err != nil {
		return fmt.Errorf("create user_conversation: %w", err)
	}
	return nil
}
func (r *userConversationRepo) UpdateTx(ctx context.Context, tx *gorm.DB, uid uint64, convID uint64, values map[string]any) error {
	if tx == nil {
		return fmt.Errorf("update user_conversation: %w", xmysql.ErrNoTransaction)
	}
	values = maps.Clone(values)
	values["state_ver"] = gorm.Expr("state_ver+1")
	if err := tx.WithContext(ctx).Table("user_conversation").Where("uid=? AND conv_id=?", uid, convID).Updates(values).Error; err != nil {
		return fmt.Errorf("update user_conversation: %w", err)
	}
	return nil
}

func (r *userConversationRepo) ChangesTx(ctx context.Context, tx *gorm.DB, uid uint64, afterVer uint64, afterID uint64, full bool, limit int) ([]*dto.UserConversation, error) {
	if tx == nil {
		return nil, xmysql.ErrNoTransaction
	}
	var rows []*dto.UserConversation
	q := tx.WithContext(ctx).Table("user_conversation").Select(userConversationColumns).Where("uid=? AND conv_type=2 AND (group_ver>? OR (group_ver=? AND conv_id>?))", uid, afterVer, afterVer, afterID)
	if full {
		q = q.Where("removed_ts=0")
	}
	if err := q.Order("group_ver,conv_id").Limit(limit + 1).Find(&rows).Error; err != nil {
		return nil, fmt.Errorf("query user group changes: %w", err)
	}
	return rows, nil
}
func (r *userConversationRepo) SetRemarkTx(ctx context.Context, tx *gorm.DB, uid uint64, convID uint64, remark string, now uint64) error {
	if tx == nil {
		return xmysql.ErrNoTransaction
	}
	if err := tx.WithContext(ctx).Table("user_conversation").Where("uid=? AND conv_id=? AND conv_type=1", uid, convID).Updates(map[string]any{"remark": remark, "updated_ts": now, "state_ver": gorm.Expr("state_ver+1")}).Error; err != nil {
		return fmt.Errorf("sync private friend remark: %w", err)
	}
	return nil
}

func (r *userConversationRepo) Scan(ctx context.Context, uid uint64, afterID uint64, limit int) ([]*dto.UserConversation, error) {
	rows := make([]*dto.UserConversation, 0)
	err := r.db.WithContext(ctx).Table("user_conversation").Select(userConversationColumns).Where("uid=? AND conv_id>? AND member_status=0 AND removed_ts=0", uid, afterID).Order("conv_id").Limit(limit).Find(&rows).Error
	if err != nil {
		return nil, fmt.Errorf("scan user conversations: %w", err)
	}
	return rows, nil
}

func (r *userConversationRepo) SetState(ctx context.Context, uid uint64, convID uint64, values map[string]any) error {
	values = maps.Clone(values)
	values["state_ver"] = gorm.Expr("state_ver+1")
	result := r.db.WithContext(ctx).Table("user_conversation").Where("uid=? AND conv_id=? AND member_status=0 AND removed_ts=0", uid, convID).Updates(values)
	if result.Error != nil {
		return fmt.Errorf("set personal conversation state: %w", result.Error)
	}
	if result.RowsAffected != 1 {
		return fmt.Errorf("set personal conversation state: %w", gorm.ErrRecordNotFound)
	}
	return nil
}

func (r *userConversationRepo) ListIDs(ctx context.Context, uid uint64, afterID uint64, limit int) ([]uint64, error) {
	// Restrict this ordered ID-only scan to its covering index. MySQL can otherwise
	// choose a group-version index, scan the entire user and filesort before LIMIT.
	var ids []uint64
	if err := xmysql.UsePrimary(r.db).WithContext(ctx).Table("user_conversation USE INDEX (idx_user_list_versions)").Where("uid=? AND conv_id>? AND member_status=0 AND removed_ts=0", uid, afterID).Order("conv_id").Limit(limit).Pluck("conv_id", &ids).Error; err != nil {
		return nil, fmt.Errorf("page personal conversation IDs: %w", err)
	}
	return ids, nil
}
func (r *userConversationRepo) FindListSettings(ctx context.Context, uid uint64, convIDs []uint64) ([]*dto.ConversationListSettings, error) {
	var rows []*dto.ConversationListSettings
	if len(convIDs) == 0 {
		return rows, nil
	}
	if err := xmysql.UsePrimary(r.db).WithContext(ctx).Table("user_conversation").
		Select(userConversationListColumns).
		Where("uid=? AND conv_id IN ? AND member_status=0 AND removed_ts=0", uid, convIDs).
		Find(&rows).Error; err != nil {
		return nil, fmt.Errorf("query batch conversation list settings: %w", err)
	}
	return rows, nil
}

func (r *userConversationRepo) SetStateTx(ctx context.Context, tx *gorm.DB, uid uint64, convID uint64, values map[string]any) (uint64, error) {
	if tx == nil {
		return 0, fmt.Errorf("set personal state: %w", xmysql.ErrNoTransaction)
	}
	updates := make(map[string]any, len(values)+1)
	maps.Copy(updates, values)
	updates["state_ver"] = gorm.Expr("state_ver+1")
	result := tx.WithContext(ctx).Table("user_conversation").
		Where("uid=? AND conv_id=? AND member_status=0 AND removed_ts=0", uid, convID).
		Updates(updates)
	if result.Error != nil {
		return 0, fmt.Errorf("set personal state: %w", result.Error)
	}
	if result.RowsAffected != 1 {
		return 0, fmt.Errorf("set personal state: %w", gorm.ErrRecordNotFound)
	}
	// 更新持有该行写锁，在提交前读取本次操作的版本。
	var row dto.UserConversationVersion
	err := tx.WithContext(ctx).Table("user_conversation").
		Select("state_ver").Where("uid=? AND conv_id=?", uid, convID).Take(&row).Error
	if err != nil {
		return 0, fmt.Errorf("read updated personal state version: %w", err)
	}
	return row.StateVer, nil
}
func (r *userConversationRepo) FindActiveIDs(ctx context.Context, uid uint64, ids []uint64) ([]uint64, error) {
	var result []uint64
	if len(ids) == 0 {
		return result, nil
	}
	if err := xmysql.UsePrimary(r.db).WithContext(ctx).Table("user_conversation").
		Where("uid=? AND conv_id IN ? AND member_status=0 AND removed_ts=0", uid, ids).Pluck("conv_id", &result).Error; err != nil {
		return nil, fmt.Errorf("filter owned conversation candidates: %w", err)
	}
	return result, nil
}

func (r *userConversationRepo) UpsertManyTx(ctx context.Context, tx *gorm.DB, rows []*po.UserConversation) error {
	if tx == nil {
		return fmt.Errorf("upsert batch personal conversations: %w", xmysql.ErrNoTransaction)
	}
	if len(rows) == 0 {
		return nil
	}
	updates := clause.AssignmentColumns([]string{
		"conv_type", "group_ver", "removed_ts", "member_status", "role",
		"min_visible_seq", "clear_seq", "updated_ts",
	})
	updates = append(updates, clause.Assignment{
		Column: clause.Column{Name: "state_ver"},
		Value:  gorm.Expr("user_conversation.state_ver+1"),
	})
	if err := tx.WithContext(ctx).Clauses(clause.OnConflict{DoUpdates: updates}).CreateInBatches(rows, userConversationWriteBatchSize).Error; err != nil {
		return fmt.Errorf("upsert batch personal conversations: %w", err)
	}
	return nil
}

// FindVersions 只读取本页有效关系的版本，不加载本人全部会话。
func (r *userConversationRepo) FindVersions(ctx context.Context, uid uint64, convIDs []uint64) ([]*dto.UserConversationVersion, error) {
	rows := make([]*dto.UserConversationVersion, 0, len(convIDs))
	if len(convIDs) == 0 {
		return rows, nil
	}
	if err := xmysql.UsePrimary(r.db).WithContext(ctx).Table("user_conversation").
		Select("conv_id,state_ver,min_visible_seq,clear_seq,created_ts").
		Where("uid=? AND conv_id IN ? AND member_status=0 AND removed_ts=0", uid, convIDs).
		Find(&rows).Error; err != nil {
		return nil, fmt.Errorf("query page personal conversation versions: %w", err)
	}
	return rows, nil
}

func (r *userConversationRepo) FindProjectionSettings(ctx context.Context, uid uint64, convIDs []uint64) ([]*dto.ConversationListSettings, error) {
	var rows []*dto.ConversationListSettings
	if len(convIDs) == 0 {
		return rows, nil
	}
	if err := xmysql.UsePrimary(r.db).WithContext(ctx).Table("user_conversation").
		Select("uid,conv_id,min_visible_seq,clear_seq,pinned_order,hidden_seq,deleted_ts").
		Where("uid=? AND conv_id IN ? AND member_status=0 AND removed_ts=0", uid, convIDs).
		Find(&rows).Error; err != nil {
		return nil, fmt.Errorf("query projection personal boundaries: %w", err)
	}
	return rows, nil
}
