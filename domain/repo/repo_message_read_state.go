package repo

import (
	"context"
	"fmt"
	"slices"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"lark/domain/po"
	"lark/pkg/common/xmysql"
	dto "lark/pkg/proto/dto_msg"
)

type MessageReadStateRepository interface {
	IncrementSenderCountsTx(ctx context.Context, tx *gorm.DB, rows []po.MessageReadState) error
	AppendPreviewsTx(ctx context.Context, tx *gorm.DB, rows []po.MessageReadState) error
	ReplaceRecalledPreviewTx(ctx context.Context, tx *gorm.DB, convID uint64, uids []uint64, originalSeq uint64, noticeSeq uint64, now uint64) error
	ListVersions(ctx context.Context, uid uint64) ([]*dto.MessageStateVersion, error)
	AdjustCountsTx(ctx context.Context, tx *gorm.DB, convID uint64, uids []uint64, delta int64) error
	RecallTargetsTx(ctx context.Context, tx *gorm.DB, convID uint64, seq uint64, uids []uint64) error
	RecordDeleteTx(ctx context.Context, tx *gorm.DB, convID uint64, uid uint64, seq uint64, countable bool) error
	ReadSeq(ctx context.Context, convID uint64, uid uint64) (uint64, error)
	ReadSeqTx(ctx context.Context, tx *gorm.DB, convID uint64, uid uint64) (uint64, error)
	StoreReadTx(ctx context.Context, tx *gorm.DB, convID uint64, uid uint64, readSeq uint64, msgCount int64) error
	Readers(ctx context.Context, convID uint64, msgSeq uint64, afterUID uint64, limit uint32) ([]*dto.Reader, error)
}
type messageReadStateRepository struct{ db *gorm.DB }

func NewMessageReadStateRepository(db *gorm.DB) MessageReadStateRepository {
	return &messageReadStateRepository{db: db}
}

// AdjustCountsTx 在会话提交锁内调整参与者基线。正数抵消公共消息，负数增加定向未读。
func (r *messageReadStateRepository) AdjustCountsTx(ctx context.Context, tx *gorm.DB, convID uint64, uids []uint64, delta int64) error {
	if tx == nil {
		return xmysql.ErrNoTransaction
	}
	if len(uids) == 0 {
		return nil
	}
	rows := make([]po.MessageReadState, 0, len(uids))
	for _, uid := range uids {
		rows = append(rows, po.MessageReadState{ConvId: convID, Uid: uid, MsgCount: delta})
	}
	conflict := clause.OnConflict{DoUpdates: clause.Assignments(map[string]any{"msg_count": gorm.Expr("msg_count + ?", delta)})}
	if err := tx.WithContext(ctx).
		Select("conv_id", "uid", "msg_count").
		Session(&gorm.Session{SkipDefaultTransaction: true}).Clauses(conflict).CreateInBatches(rows, messageWriteBatchSize).Error; err != nil {
		return fmt.Errorf("adjust member count: %w", err)
	}
	return nil
}

func (r *messageReadStateRepository) RecallTargetsTx(ctx context.Context, tx *gorm.DB, convID uint64, seq uint64, uids []uint64) error {
	if tx == nil {
		return xmysql.ErrNoTransaction
	}
	if len(uids) == 0 {
		return nil
	}
	if err := tx.WithContext(ctx).Table("message_read_state").Where("conv_id=? AND read_seq<? AND uid IN ?", convID, seq, uids).UpdateColumn("msg_count", gorm.Expr("msg_count+1")).Error; err != nil {
		return fmt.Errorf("adjust recalled target counts: %w", err)
	}
	return nil
}

// ReadSeqTx 在会话提交锁内读取当前水位。尚无个人记录时返回零。
func (r *messageReadStateRepository) ReadSeqTx(ctx context.Context, tx *gorm.DB, convID uint64, uid uint64) (uint64, error) {
	if tx == nil {
		return 0, xmysql.ErrNoTransaction
	}
	var seq uint64
	if err := tx.WithContext(ctx).Table("message_read_state").Select("read_seq").Where("conv_id=? AND uid=?", convID, uid).Scan(&seq).Error; err != nil {
		return 0, fmt.Errorf("query current read sequence: %w", err)
	}
	return seq, nil
}

// StoreReadTx 仅在调用方持有提交水位锁、确认已读位置前进后写入，保留个人删除标记。
func (r *messageReadStateRepository) StoreReadTx(ctx context.Context, tx *gorm.DB, convID uint64, uid uint64, readSeq uint64, msgCount int64) error {
	if tx == nil {
		return xmysql.ErrNoTransaction
	}
	row := &po.MessageReadState{ConvId: convID, Uid: uid, ReadSeq: readSeq, MsgCount: msgCount, StateVer: 1}
	updates := clause.Assignments(map[string]any{
		"read_seq":  readSeq,
		"msg_count": msgCount,
		"state_ver": gorm.Expr("state_ver+1"),
	})
	if err := tx.WithContext(ctx).
		Select("conv_id", "uid", "read_seq", "state_ver", "msg_count").
		Clauses(clause.OnConflict{DoUpdates: updates}).Create(row).Error; err != nil {
		return fmt.Errorf("store advanced read position: %w", err)
	}
	return nil
}

func (r *messageReadStateRepository) Readers(ctx context.Context, convID uint64, msgSeq uint64, afterUID uint64, limit uint32) ([]*dto.Reader, error) {
	var data []*dto.Reader
	err := r.db.WithContext(ctx).Table("message_read_state").Select("uid,read_seq").Where("conv_id=? AND read_seq>=? AND uid>?", convID, msgSeq, afterUID).Order("uid ASC").Limit(int(limit)).Find(&data).Error
	if err != nil {
		return nil, fmt.Errorf("query message readers: %w", err)
	}
	return data, nil
}

func (r *messageReadStateRepository) ReadSeq(ctx context.Context, convID uint64, uid uint64) (uint64, error) {
	var seq uint64
	if err := r.db.WithContext(ctx).Table("message_read_state").Select("read_seq").Where("conv_id=? AND uid=?", convID, uid).Scan(&seq).Error; err != nil {
		return 0, fmt.Errorf("query personal read sequence: %w", err)
	}
	return seq, nil
}

// RecordDeleteTx 同一条写入记录删除标志、个人版本及尚未读到的消息抵扣。
func (r *messageReadStateRepository) RecordDeleteTx(ctx context.Context, tx *gorm.DB, convID uint64, uid uint64, seq uint64, countable bool) error {
	if tx == nil {
		return xmysql.ErrNoTransaction
	}
	row := &po.MessageReadState{ConvId: convID, Uid: uid, StateVer: 1, HasDeletes: true}
	updates := map[string]any{"state_ver": gorm.Expr("state_ver+1"), "has_deletes": true}
	if countable {
		row.MsgCount = 1
		updates["msg_count"] = gorm.Expr("msg_count+IF(read_seq<?,1,0)", seq)
	}
	if err := tx.WithContext(ctx).
		Select("conv_id", "uid", "state_ver", "has_deletes", "msg_count").
		Clauses(clause.OnConflict{DoUpdates: clause.Assignments(updates)}).Create(row).Error; err != nil {
		return fmt.Errorf("record personal deletion and count: %w", err)
	}
	return nil
}

func (r *messageReadStateRepository) ListVersions(ctx context.Context, uid uint64) ([]*dto.MessageStateVersion, error) {
	var rows []*dto.MessageStateVersion
	if err := r.db.WithContext(ctx).Table("message_read_state").Select("conv_id,state_ver").Where("uid=?", uid).Find(&rows).Error; err != nil {
		return nil, fmt.Errorf("query personal message versions: %w", err)
	}
	return rows, nil
}

// AppendPreviewsTx 在会话锁内更新定向摘要。MsgCount 是本次增量，不能覆盖已有基线。
func (r *messageReadStateRepository) AppendPreviewsTx(ctx context.Context, tx *gorm.DB, rows []po.MessageReadState) error {
	if tx == nil {
		return xmysql.ErrNoTransaction
	}
	if len(rows) == 0 {
		return nil
	}
	updates := clause.AssignmentColumns([]string{"preview_msg_seq", "preview_visible_from_seq", "preview_srv_ts"})
	updates = append(updates, clause.Assignment{Column: clause.Column{Name: "msg_count"}, Value: gorm.Expr("msg_count + VALUES(msg_count)")})
	err := tx.WithContext(ctx).
		Select("conv_id", "uid", "msg_count", "preview_msg_seq", "preview_visible_from_seq", "preview_srv_ts").
		Session(&gorm.Session{SkipDefaultTransaction: true}).Clauses(clause.OnConflict{DoUpdates: updates}).
		CreateInBatches(rows, messageWriteBatchSize).Error
	if err != nil {
		return fmt.Errorf("append personal previews and counts: %w", err)
	}
	return nil
}

// 只有当前摘要指向原消息时才替换，保留原始可见位置。
func (r *messageReadStateRepository) ReplaceRecalledPreviewTx(ctx context.Context, tx *gorm.DB, convID uint64, audienceUIDs []uint64, originalSeq uint64, noticeSeq uint64, now uint64) error {
	if tx == nil {
		return xmysql.ErrNoTransaction
	}
	for batch := range slices.Chunk(audienceUIDs, messageWriteBatchSize) {
		err := tx.WithContext(ctx).Model(&po.MessageReadState{}).
			Where("conv_id=? AND uid IN ? AND preview_msg_seq=?", convID, batch, originalSeq).
			Updates(map[string]any{"preview_msg_seq": noticeSeq, "preview_srv_ts": now}).Error
		if err != nil {
			return fmt.Errorf("replace recalled message previews: %w", err)
		}
	}
	return nil
}

// IncrementSenderCountsTx 公共批量转发仅抵消每个会话发送者自己的未读增量。
// 不覆盖read_seq、state_ver、删除和个人摘要，不按接收成员写扩散。
func (r *messageReadStateRepository) IncrementSenderCountsTx(ctx context.Context, tx *gorm.DB, rows []po.MessageReadState) error {
	if tx == nil {
		return xmysql.ErrNoTransaction
	}
	if len(rows) == 0 {
		return nil
	}
	if err := tx.WithContext(ctx).Select("conv_id", "uid", "msg_count").Clauses(clause.OnConflict{DoUpdates: clause.Assignments(map[string]any{"msg_count": gorm.Expr("msg_count+VALUES(msg_count)")})}).CreateInBatches(rows, messageWriteBatchSize).Error; err != nil {
		return fmt.Errorf("increment batch sender count bases: %w", err)
	}
	return nil
}
