package repo

import (
	"context"
	"fmt"
	"maps"

	"lark/domain/po"
	"lark/pkg/common/xmysql"
	"lark/pkg/constant"
	groupdto "lark/pkg/proto/dto_group"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	dto "lark/pkg/proto/dto_msg"
)

const (
	conversationListColumns   = "conv_id,conv_type,conv_status,permissions,avatar,conv_name,clear_seq,member_count,member_ver"
	conversationDetailColumns = "conv_id,creator_uid,conv_type,conv_status,permissions,avatar,conv_name,about,clear_seq,member_count,member_ver,created_ts,updated_ts"
)

type ConversationRepository interface {
	GroupCard(ctx context.Context, convID uint64) (*groupdto.GroupCard, error)
	FindAccess(ctx context.Context, convIDs []uint64) ([]*dto.Access, error)
	FindProjectionInfo(ctx context.Context, convIDs []uint64) ([]*groupdto.ConversationListInfo, error)
	FindVersions(ctx context.Context, convIDs []uint64) ([]*groupdto.ConversationVersion, error)
	FindListInfo(ctx context.Context, convIDs []uint64) ([]*groupdto.ConversationListInfo, error)
	ListInfo(ctx context.Context, convID uint64) (*groupdto.ConversationListInfo, error)
	LockPrivateTx(ctx context.Context, tx *gorm.DB, low uint64, high uint64) (*groupdto.Conversation, error)
	FindDetails(ctx context.Context, convIDs []uint64) ([]*groupdto.Conversation, error)
	Search(ctx context.Context, ids []uint64, keyword string, afterID uint64, limit int) ([]*groupdto.Conversation, error)
	Detail(ctx context.Context, convID uint64) (*groupdto.Conversation, error)
	LockTx(ctx context.Context, tx *gorm.DB, convID uint64) (*groupdto.Conversation, error)
	CreateTx(ctx context.Context, tx *gorm.DB, row *po.Conversation) error
	UpdateTx(ctx context.Context, tx *gorm.DB, convID uint64, values map[string]any) error

	Get(ctx context.Context, convID uint64) (*dto.Access, error)
}

type conversationRepository struct{ db *gorm.DB }

func NewConversationRepository(db *gorm.DB) ConversationRepository {
	return &conversationRepository{db: db}
}
func (r *conversationRepository) ListInfo(ctx context.Context, convID uint64) (*groupdto.ConversationListInfo, error) {
	var row groupdto.ConversationListInfo
	if err := r.db.WithContext(ctx).Table("conversation").Select(conversationListColumns).Where("conv_id=? AND deleted_ts=0", convID).Take(&row).Error; err != nil {
		return nil, fmt.Errorf("query conversation list info: %w", err)
	}
	return &row, nil
}

func (r *conversationRepository) Get(ctx context.Context, convID uint64) (*dto.Access, error) {
	var data dto.Access
	err := xmysql.UsePrimary(r.db).WithContext(ctx).Table("conversation").Select("conv_id,conv_type,conv_status,permissions,clear_seq,member_ver,private_uid_low,private_uid_high").Where("conv_id=? AND deleted_ts=0", convID).Take(&data).Error
	if err != nil {
		return nil, fmt.Errorf("query conversation: %w", err)
	}
	return &data, nil
}

func (r *conversationRepository) Detail(ctx context.Context, convID uint64) (*groupdto.Conversation, error) {
	var row groupdto.Conversation
	if err := r.db.WithContext(ctx).Table("conversation").Select(conversationDetailColumns).Where("conv_id=? AND deleted_ts=0", convID).Take(&row).Error; err != nil {
		return nil, fmt.Errorf("query conversation detail: %w", err)
	}
	return &row, nil
}
func (r *conversationRepository) LockTx(ctx context.Context, tx *gorm.DB, convID uint64) (*groupdto.Conversation, error) {
	if tx == nil {
		return nil, xmysql.ErrNoTransaction
	}
	var row groupdto.Conversation
	if err := tx.WithContext(ctx).Table("conversation").Select("conv_id,conv_type,conv_status,permissions,member_count,member_ver").Clauses(clause.Locking{Strength: "UPDATE"}).Where("conv_id=? AND deleted_ts=0", convID).Take(&row).Error; err != nil {
		return nil, fmt.Errorf("lock conversation: %w", err)
	}
	return &row, nil
}
func (r *conversationRepository) CreateTx(ctx context.Context, tx *gorm.DB, row *po.Conversation) error {
	if tx == nil {
		return xmysql.ErrNoTransaction
	}
	if err := tx.WithContext(ctx).Create(row).Error; err != nil {
		return fmt.Errorf("create conversation: %w", err)
	}
	return nil
}
func (r *conversationRepository) UpdateTx(ctx context.Context, tx *gorm.DB, convID uint64, values map[string]any) error {
	if tx == nil {
		return xmysql.ErrNoTransaction
	}
	values = maps.Clone(values)
	values["sync_ver"] = gorm.Expr("sync_ver+1")
	if err := tx.WithContext(ctx).Table("conversation").Where("conv_id=? AND deleted_ts=0", convID).Updates(values).Error; err != nil {
		return fmt.Errorf("update conversation: %w", err)
	}
	return nil
}

func (r *conversationRepository) Search(ctx context.Context, ids []uint64, keyword string, afterID uint64, limit int) ([]*groupdto.Conversation, error) {
	var rows []*groupdto.Conversation
	if len(ids) == 0 {
		return rows, nil
	}
	q := r.db.WithContext(ctx).Table("conversation").Select(conversationDetailColumns).Where("conv_id IN ? AND conv_id>? AND conv_type=2 AND conv_status=0 AND deleted_ts=0", ids, afterID)
	if err := q.Where("conv_name LIKE ? OR CAST(conv_id AS CHAR)=?", "%"+keyword+"%", keyword).Order("conv_id").Limit(limit + 1).Find(&rows).Error; err != nil {
		return nil, fmt.Errorf("search public groups: %w", err)
	}
	return rows, nil
}

// LockPrivateTx follows the same conversation-before-list-state order as private creation.
func (r *conversationRepository) LockPrivateTx(ctx context.Context, tx *gorm.DB, low uint64, high uint64) (*groupdto.Conversation, error) {
	if tx == nil {
		return nil, xmysql.ErrNoTransaction
	}
	var row groupdto.Conversation
	if err := tx.WithContext(ctx).Table("conversation").Select("conv_id,conv_type,member_ver").Clauses(clause.Locking{Strength: "UPDATE"}).Where("private_uid_low=? AND private_uid_high=? AND conv_type=1 AND deleted_ts=0", low, high).Take(&row).Error; err != nil {
		return nil, fmt.Errorf("lock private pair conversation: %w", err)
	}
	return &row, nil
}
func (r *conversationRepository) FindDetails(ctx context.Context, convIDs []uint64) ([]*groupdto.Conversation, error) {
	rows := make([]*groupdto.Conversation, 0, len(convIDs))
	if len(convIDs) == 0 {
		return rows, nil
	}
	if err := r.db.WithContext(ctx).Table("conversation").Select(conversationDetailColumns).Where("conv_id IN ? AND conv_type=2 AND conv_status=0 AND deleted_ts=0", convIDs).Find(&rows).Error; err != nil {
		return nil, fmt.Errorf("query group list details: %w", err)
	}
	return rows, nil
}

func (r *conversationRepository) FindListInfo(ctx context.Context, convIDs []uint64) ([]*groupdto.ConversationListInfo, error) {
	var rows []*groupdto.ConversationListInfo
	if len(convIDs) == 0 {
		return rows, nil
	}
	if err := xmysql.UsePrimary(r.db).WithContext(ctx).Table("conversation").
		Select(conversationListColumns).
		Where("conv_id IN ? AND deleted_ts=0", convIDs).
		Find(&rows).Error; err != nil {
		return nil, fmt.Errorf("query batch conversation list metadata: %w", err)
	}
	return rows, nil
}

func (r *conversationRepository) FindVersions(ctx context.Context, convIDs []uint64) ([]*groupdto.ConversationVersion, error) {
	rows := make([]*groupdto.ConversationVersion, 0, len(convIDs))
	if len(convIDs) == 0 {
		return rows, nil
	}
	if err := xmysql.UsePrimary(r.db).WithContext(ctx).Table("conversation").
		Select("conv_id,sync_ver").
		Where("conv_id IN ? AND deleted_ts=0", convIDs).
		Find(&rows).Error; err != nil {
		return nil, fmt.Errorf("query shared conversation versions: %w", err)
	}
	return rows, nil
}

func (r *conversationRepository) FindProjectionInfo(ctx context.Context, convIDs []uint64) ([]*groupdto.ConversationListInfo, error) {
	var rows []*groupdto.ConversationListInfo
	if len(convIDs) == 0 {
		return rows, nil
	}
	if err := xmysql.UsePrimary(r.db).WithContext(ctx).Table("conversation").
		Select("conv_id,conv_type,clear_seq").
		Where("conv_id IN ? AND deleted_ts=0", convIDs).
		Find(&rows).Error; err != nil {
		return nil, fmt.Errorf("query projection conversation boundaries: %w", err)
	}
	return rows, nil
}

func (r *conversationRepository) FindAccess(ctx context.Context, convIDs []uint64) ([]*dto.Access, error) {
	rows := make([]*dto.Access, 0, len(convIDs))
	if len(convIDs) == 0 {
		return rows, nil
	}
	if err := xmysql.UsePrimary(r.db).WithContext(ctx).Table("conversation").
		Select("conv_id,conv_type,conv_status,permissions,clear_seq,member_ver,private_uid_low,private_uid_high").
		Where("conv_id IN ? AND deleted_ts=0", convIDs).
		Find(&rows).Error; err != nil {
		return nil, fmt.Errorf("batch query conversation access: %w", err)
	}
	return rows, nil
}

func (r *conversationRepository) GroupCard(ctx context.Context, convID uint64) (*groupdto.GroupCard, error) {
	var row groupdto.GroupCard
	if err := r.db.WithContext(ctx).Table("conversation").
		Select("conv_id,conv_name,avatar,about,member_count,conv_status").
		Where("conv_id=? AND conv_type=? AND deleted_ts=0", convID, constant.ConversationTypeGroup).
		Take(&row).Error; err != nil {
		return nil, fmt.Errorf("query group card: %w", err)
	}
	return &row, nil
}
