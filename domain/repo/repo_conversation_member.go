package repo

import (
	"context"
	"fmt"

	"lark/domain/po"
	"lark/pkg/common/xmysql"
	"lark/pkg/constant"
	groupdto "lark/pkg/proto/dto_group"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	dto "lark/pkg/proto/dto_msg"
)

// conversationMemberWriteBatchSize 限制每批写入的会话成员记录数。
const conversationMemberWriteBatchSize = 500

type ConversationMemberRepository interface {
	CardMembership(ctx context.Context, convID uint64, uid uint64) (*groupdto.ConversationMember, error)
	FindDisplays(ctx context.Context, convID uint64, uids []uint64) ([]*groupdto.MemberSearchItem, error)
	FindAccess(ctx context.Context, convIDs []uint64, uid uint64) ([]*dto.Access, error)
	ApprovalUIDsTx(ctx context.Context, tx *gorm.DB, convID uint64) ([]uint64, error)
	ApprovalGroups(ctx context.Context, uid uint64) ([]uint64, error)
	GetTx(ctx context.Context, tx *gorm.DB, convID uint64, uid uint64) (*groupdto.ConversationMember, error)
	FindStatusesTx(ctx context.Context, tx *gorm.DB, convID uint64, uids []uint64) ([]*groupdto.ConversationMember, error)
	UpsertManyTx(ctx context.Context, tx *gorm.DB, rows []*po.ConversationMember) error
	List(ctx context.Context, convID uint64, afterUID uint64, limit int) ([]*groupdto.ConversationMember, error)
	ActiveUIDsTx(ctx context.Context, tx *gorm.DB, convID uint64) ([]uint64, error)
	Detail(ctx context.Context, convID uint64, uid uint64) (*groupdto.ConversationMember, error)
	LockTx(ctx context.Context, tx *gorm.DB, convID uint64, uid uint64) (*groupdto.ConversationMember, error)
	CreateTx(ctx context.Context, tx *gorm.DB, row *po.ConversationMember) error
	UpdateTx(ctx context.Context, tx *gorm.DB, convID uint64, uid uint64, values map[string]any) error

	LatestVersion(ctx context.Context, convID uint64) (uint64, error)
	Changes(ctx context.Context, convID uint64, afterVer uint64, afterUID uint64, limit int) ([]*dto.MemberChange, error)
	Get(ctx context.Context, convID uint64, uid uint64) (*dto.Access, error)
	Find(ctx context.Context, convID uint64, uids []uint64) ([]*dto.Member, error)
}
type conversationMemberRepository struct{ db *gorm.DB }

func NewConversationMemberRepository(db *gorm.DB) ConversationMemberRepository {
	return &conversationMemberRepository{db: db}
}
func (r *conversationMemberRepository) Get(ctx context.Context, convID uint64, uid uint64) (*dto.Access, error) {
	var data dto.Access
	err := xmysql.UsePrimary(r.db).WithContext(ctx).Table("conversation_member").Select("member_uid,role,admin_rights,banned_rights,banned_until_ts,min_visible_seq,clear_seq AS member_clear_seq,alias,join_ver").Where("conv_id=? AND member_uid=? AND member_status=0", convID, uid).Take(&data).Error
	if err != nil {
		return nil, fmt.Errorf("query conversation member: %w", err)
	}
	return &data, nil
}
func (r *conversationMemberRepository) Find(ctx context.Context, convID uint64, uids []uint64) ([]*dto.Member, error) {
	var data []*dto.Member
	if len(uids) == 0 {
		return data, nil
	}
	err := xmysql.UsePrimary(r.db).WithContext(ctx).Table("conversation_member").Select("member_uid,min_visible_seq,clear_seq").Where("conv_id=? AND member_uid IN ? AND member_status=0", convID, uids).Find(&data).Error
	if err != nil {
		return nil, fmt.Errorf("query explicit conversation members: %w", err)
	}
	return data, nil
}

// LatestVersion利用(conv_id,member_ver,member_uid)索引末端读取，不扫描全群。
func (r *conversationMemberRepository) LatestVersion(ctx context.Context, convID uint64) (uint64, error) {
	var version uint64
	err := xmysql.UsePrimary(r.db).WithContext(ctx).Table("conversation_member").Select("COALESCE(MAX(member_ver),0)").Where("conv_id=?", convID).Scan(&version).Error
	if err != nil {
		return 0, fmt.Errorf("query latest member version: %w", err)
	}
	return version, nil
}

func (r *conversationMemberRepository) Changes(ctx context.Context, convID uint64, afterVer uint64, afterUID uint64, limit int) ([]*dto.MemberChange, error) {
	var members []*dto.MemberChange
	// 显式范围条件使用索引前缀；同版本多人变更以UID继续，不用OFFSET。
	err := xmysql.UsePrimary(r.db).WithContext(ctx).Table("conversation_member").Select("member_uid,member_ver,member_status").Where("conv_id=? AND (member_ver>? OR (member_ver=? AND member_uid>?))", convID, afterVer, afterVer, afterUID).Order("member_ver,member_uid").Limit(limit).Find(&members).Error
	if err != nil {
		return nil, fmt.Errorf("query member changes: %w", err)
	}
	return members, nil
}

func (r *conversationMemberRepository) Detail(ctx context.Context, convID uint64, uid uint64) (*groupdto.ConversationMember, error) {
	var row groupdto.ConversationMember
	if err := r.db.WithContext(ctx).Table("conversation_member").Select("conv_id,member_uid,alias,role,member_status,admin_rights,banned_rights,banned_until_ts,join_source,inviter_uid,joined_ts,left_ts,min_visible_seq,clear_seq,member_ver,created_ts,updated_ts").Where("conv_id=? AND member_uid=?", convID, uid).Take(&row).Error; err != nil {
		return nil, fmt.Errorf("query conversation_member detail: %w", err)
	}
	return &row, nil
}
func (r *conversationMemberRepository) LockTx(ctx context.Context, tx *gorm.DB, convID uint64, uid uint64) (*groupdto.ConversationMember, error) {
	if tx == nil {
		return nil, xmysql.ErrNoTransaction
	}
	var row groupdto.ConversationMember
	if err := tx.WithContext(ctx).Table("conversation_member").Select("conv_id,member_uid,role,member_status,admin_rights,banned_rights,banned_until_ts,min_visible_seq,clear_seq").Clauses(clause.Locking{Strength: "UPDATE"}).Where("conv_id=? AND member_uid=?", convID, uid).Take(&row).Error; err != nil {
		return nil, fmt.Errorf("lock conversation_member: %w", err)
	}
	return &row, nil
}
func (r *conversationMemberRepository) CreateTx(ctx context.Context, tx *gorm.DB, row *po.ConversationMember) error {
	if tx == nil {
		return xmysql.ErrNoTransaction
	}
	if err := tx.WithContext(ctx).Create(row).Error; err != nil {
		return fmt.Errorf("create conversation_member: %w", err)
	}
	return nil
}
func (r *conversationMemberRepository) UpdateTx(ctx context.Context, tx *gorm.DB, convID uint64, uid uint64, values map[string]any) error {
	if tx == nil {
		return xmysql.ErrNoTransaction
	}
	if err := tx.WithContext(ctx).Table("conversation_member").Where("conv_id=? AND member_uid=?", convID, uid).Updates(values).Error; err != nil {
		return fmt.Errorf("update conversation_member: %w", err)
	}
	return nil
}

func (r *conversationMemberRepository) List(ctx context.Context, convID uint64, afterUID uint64, limit int) ([]*groupdto.ConversationMember, error) {
	var rows []*groupdto.ConversationMember
	if err := r.db.WithContext(ctx).Table("conversation_member").Select("conv_id,member_uid,alias,role,member_status,admin_rights,banned_rights,banned_until_ts,join_source,inviter_uid,joined_ts,left_ts,min_visible_seq,clear_seq,member_ver,created_ts,updated_ts").Where("conv_id=? AND member_uid>? AND member_status=0", convID, afterUID).Order("member_uid").Limit(limit + 1).Find(&rows).Error; err != nil {
		return nil, fmt.Errorf("list group members: %w", err)
	}
	return rows, nil
}
func (r *conversationMemberRepository) ActiveUIDsTx(ctx context.Context, tx *gorm.DB, convID uint64) ([]uint64, error) {
	if tx == nil {
		return nil, xmysql.ErrNoTransaction
	}
	var uids []uint64
	if err := tx.WithContext(ctx).Table("conversation_member").Select("member_uid").Where("conv_id=? AND member_status=0", convID).Order("member_uid").Scan(&uids).Error; err != nil {
		return nil, fmt.Errorf("query active group member ids: %w", err)
	}
	return uids, nil
}

func (r *conversationMemberRepository) UpsertManyTx(ctx context.Context, tx *gorm.DB, rows []*po.ConversationMember) error {
	if tx == nil {
		return fmt.Errorf("upsert batch conversation members: %w", xmysql.ErrNoTransaction)
	}
	if len(rows) == 0 {
		return nil
	}
	updates := clause.AssignmentColumns([]string{
		"role", "member_status", "admin_rights", "banned_rights", "banned_until_ts",
		"join_ver", "left_ts", "join_source", "inviter_uid", "joined_ts", "min_visible_seq",
		"clear_seq", "member_ver", "updated_ts",
	})
	if err := tx.WithContext(ctx).Clauses(clause.OnConflict{DoUpdates: updates}).CreateInBatches(rows, conversationMemberWriteBatchSize).Error; err != nil {
		return fmt.Errorf("upsert batch conversation members: %w", err)
	}
	return nil
}

// Initialize the read view only after locking the parent group row.
// All reads below that parent lock share its stable membership snapshot.
// The parent lock serializes membership writes; child range locks would deadlock
// overlapping users in different groups when their list-state locks are acquired.
func (r *conversationMemberRepository) FindStatusesTx(ctx context.Context, tx *gorm.DB, convID uint64, uids []uint64) ([]*groupdto.ConversationMember, error) {
	if tx == nil {
		return nil, fmt.Errorf("find batch member statuses: %w", xmysql.ErrNoTransaction)
	}
	rows := make([]*groupdto.ConversationMember, 0)
	if len(uids) == 0 {
		return rows, nil
	}
	if err := tx.WithContext(ctx).Model(&po.ConversationMember{}).Select("member_uid,member_status,member_ver,min_visible_seq,clear_seq").Where("conv_id=? AND member_uid IN ?", convID, uids).Find(&rows).Error; err != nil {
		return nil, fmt.Errorf("find batch member statuses: %w", err)
	}
	return rows, nil
}

// GetTx reads membership under an already-held parent conversation lock.
// Initialize the transaction's consistent read view only after acquiring that lock.
func (r *conversationMemberRepository) GetTx(ctx context.Context, tx *gorm.DB, convID uint64, uid uint64) (*groupdto.ConversationMember, error) {
	if tx == nil {
		return nil, fmt.Errorf("get transactional member: %w", xmysql.ErrNoTransaction)
	}
	var row groupdto.ConversationMember
	if err := tx.WithContext(ctx).Table("conversation_member").Select("conv_id,member_uid,role,member_status,admin_rights,banned_rights,banned_until_ts,min_visible_seq,clear_seq,member_ver").Where("conv_id=? AND member_uid=?", convID, uid).Take(&row).Error; err != nil {
		return nil, fmt.Errorf("get transactional member: %w", err)
	}
	return &row, nil
}

func (r *conversationMemberRepository) ApprovalUIDsTx(ctx context.Context, tx *gorm.DB, convID uint64) ([]uint64, error) {
	if tx == nil {
		return nil, fmt.Errorf("query group reviewers: %w", xmysql.ErrNoTransaction)
	}
	var uids []uint64
	err := tx.WithContext(ctx).Table("conversation_member").Select("member_uid").Where("conv_id=? AND member_status=? AND (role=? OR (role=? AND admin_rights & ? <> 0))", convID, constant.ConversationMemberActive, constant.ConversationRoleOwner, constant.ConversationRoleAdmin, constant.ConversationAdminInvite).Order("member_uid").Scan(&uids).Error
	if err != nil {
		return nil, fmt.Errorf("query group reviewers: %w", err)
	}
	return uids, nil
}

func (r *conversationMemberRepository) ApprovalGroups(ctx context.Context, uid uint64) ([]uint64, error) {
	var ids []uint64
	err := xmysql.UsePrimary(r.db).WithContext(ctx).
		Table("conversation_member").
		Select("conv_id").
		Where("member_uid=? AND member_status=? AND (role=? OR (role=? AND admin_rights & ? <> 0))",
			uid, constant.ConversationMemberActive, constant.ConversationRoleOwner,
			constant.ConversationRoleAdmin, constant.ConversationAdminInvite).
		Scan(&ids).Error
	if err != nil {
		return nil, fmt.Errorf("query approvable groups: %w", err)
	}
	return ids, nil
}

func (r *conversationMemberRepository) FindAccess(ctx context.Context, convIDs []uint64, uid uint64) ([]*dto.Access, error) {
	rows := make([]*dto.Access, 0, len(convIDs))
	if len(convIDs) == 0 {
		return rows, nil
	}
	if err := xmysql.UsePrimary(r.db).WithContext(ctx).Table("conversation_member").Select("conv_id,member_uid,role,admin_rights,banned_rights,banned_until_ts,min_visible_seq,clear_seq AS member_clear_seq,alias,join_ver").Where("conv_id IN ? AND member_uid=? AND member_status=0", convIDs, uid).Find(&rows).Error; err != nil {
		return nil, fmt.Errorf("batch query conversation_member access: %w", err)
	}
	return rows, nil
}

// FindDisplays只读取明确目标的群昵称，保留退出成员历史称呼；不能用于成员鉴权。
func (r *conversationMemberRepository) FindDisplays(ctx context.Context, convID uint64, uids []uint64) ([]*groupdto.MemberSearchItem, error) {
	rows := make([]*groupdto.MemberSearchItem, 0, len(uids))
	if len(uids) == 0 {
		return rows, nil
	}
	if err := r.db.WithContext(ctx).Table("conversation_member").Select("member_uid,alias").Where("conv_id=? AND member_uid IN ?", convID, uids).Find(&rows).Error; err != nil {
		return nil, fmt.Errorf("query explicit member displays: %w", err)
	}
	return rows, nil
}

func (r *conversationMemberRepository) CardMembership(ctx context.Context, convID uint64, uid uint64) (*groupdto.ConversationMember, error) {
	var row groupdto.ConversationMember
	if err := xmysql.UsePrimary(r.db).WithContext(ctx).Table("conversation_member").Select("member_uid,member_status,role,admin_rights").Where("conv_id=? AND member_uid=?", convID, uid).Take(&row).Error; err != nil {
		return nil, fmt.Errorf("query card membership: %w", err)
	}
	return &row, nil
}
