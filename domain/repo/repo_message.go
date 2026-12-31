package repo

import (
	"context"
	"fmt"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"lark/domain/po"
	"lark/pkg/common/xmysql"
	"lark/pkg/constant"
	dto "lark/pkg/proto/dto_msg"
	pb "lark/pkg/proto/pb_msg"
)

// messageWriteBatchSize 限制消息记录每次批量写入的条数。
const messageWriteBatchSize = 100

const messageMetadataColumns = "conv_id,msg_seq,sender_uid,visibility_scope,unread_mode,status,srv_ts,msg_type,ref_seq,change_seq"

type MessageRepository interface {
	ForwardPosition(ctx context.Context, convID uint64, srvMsgID uint64) (*dto.ForwardPosition, error)
	CreateManyTx(ctx context.Context, tx *gorm.DB, rows []*po.Message) error
	HistoryMetadata(ctx context.Context, convID uint64, cursor uint64, lower uint64, forward bool, limit int) ([]*dto.ListMessage, error)
	HistoryMessages(ctx context.Context, convID uint64, seqs []uint64) ([]*pb.Message, error)
	FindListMetadata(ctx context.Context, convID uint64, seqs []uint64) ([]*dto.ListMessage, error)
	ListMetadata(ctx context.Context, convID uint64, before uint64, lower uint64, high uint64, limit int) ([]*dto.ListMessage, error)
	FindListMessages(ctx context.Context, uid uint64, positions map[uint64]uint64) ([]*pb.MessagePreview, error)
	Sequences(ctx context.Context, convID uint64, cursor uint64, forward bool, limit uint32) ([]uint64, error)
	State(ctx context.Context, convID uint64, msgSeq uint64) (*pb.Message, error)
	Get(ctx context.Context, convID uint64, msgSeq uint64) (*pb.Message, error)
	GetTx(ctx context.Context, tx *gorm.DB, convID uint64, msgSeq uint64) (*pb.Message, error)
	CreateTx(ctx context.Context, tx *gorm.DB, data *po.Message) error
	UpdateTx(ctx context.Context, tx *gorm.DB, convID uint64, msgSeq uint64, values map[string]any) error
}
type messageRepository struct{ db *gorm.DB }

func NewMessageRepository(db *gorm.DB) MessageRepository { return &messageRepository{db: db} }

// ForwardPosition 必须同时匹配会话和服务端消息ID；仅提供定位，调用方另行实时鉴权。
func (r *messageRepository) ForwardPosition(ctx context.Context, convID uint64, srvMsgID uint64) (*dto.ForwardPosition, error) {
	var position dto.ForwardPosition
	err := xmysql.UsePrimary(r.db).WithContext(ctx).Table("message").
		Select("conv_id", "conv_type", "msg_seq", "srv_msg_id").
		Where("conv_id=? AND srv_msg_id=? AND deleted_ts=0", convID, srvMsgID).Take(&position).Error
	if err != nil {
		return nil, fmt.Errorf("query forward message position: %w", err)
	}
	return &position, nil
}

func (r *messageRepository) Get(ctx context.Context, convID uint64, msgSeq uint64) (*pb.Message, error) {
	var data pb.Message
	err := xmysql.UsePrimary(r.db).WithContext(ctx).Table("message").Select("conv_id,conv_type,msg_seq,srv_msg_id,cli_msg_id,root_seq,reply_seq,forward_parent_id,sender_uid,receiver_uid,sender_platform,sender_name,sender_avatar,source,msg_type,body,visibility_scope,unread_mode,status,sent_ts,srv_ts,ref_seq,change_seq").Where("conv_id=? AND msg_seq=? AND deleted_ts=0", convID, msgSeq).Take(&data).Error
	if err != nil {
		return nil, fmt.Errorf("query message: %w", err)
	}
	return &data, nil
}
func (r *messageRepository) GetTx(ctx context.Context, tx *gorm.DB, convID uint64, msgSeq uint64) (*pb.Message, error) {
	if tx == nil {
		return nil, xmysql.ErrNoTransaction
	}
	var data pb.Message
	err := tx.WithContext(ctx).Table("message").Clauses(clause.Locking{Strength: "UPDATE"}).Select("conv_id,conv_type,msg_seq,srv_msg_id,cli_msg_id,root_seq,reply_seq,forward_parent_id,sender_uid,receiver_uid,sender_platform,sender_name,sender_avatar,source,msg_type,body,visibility_scope,unread_mode,status,sent_ts,srv_ts,ref_seq,change_seq").Where("conv_id=? AND msg_seq=? AND deleted_ts=0", convID, msgSeq).Take(&data).Error
	if err != nil {
		return nil, fmt.Errorf("lock message: %w", err)
	}
	return &data, nil
}
func (r *messageRepository) CreateTx(ctx context.Context, tx *gorm.DB, data *po.Message) error {
	if tx == nil {
		return xmysql.ErrNoTransaction
	}
	if err := tx.WithContext(ctx).Create(data).Error; err != nil {
		return fmt.Errorf("create message: %w", err)
	}
	return nil
}
func (r *messageRepository) UpdateTx(ctx context.Context, tx *gorm.DB, convID uint64, msgSeq uint64, values map[string]any) error {
	if tx == nil {
		return xmysql.ErrNoTransaction
	}
	q := tx.WithContext(ctx).Table("message").Where("conv_id=? AND msg_seq=? AND deleted_ts=0", convID, msgSeq).Updates(values)
	if q.Error != nil {
		return fmt.Errorf("update message: %w", q.Error)
	}
	if q.RowsAffected != 1 {
		return gorm.ErrRecordNotFound
	}
	return nil
}

func (r *messageRepository) State(ctx context.Context, convID uint64, msgSeq uint64) (*pb.Message, error) {
	var m pb.Message
	err := xmysql.UsePrimary(r.db).WithContext(ctx).Table("message").Select("conv_id,msg_seq,status,change_seq,visibility_scope").Where("conv_id=? AND msg_seq=? AND deleted_ts=0", convID, msgSeq).Take(&m).Error
	if err != nil {
		return nil, fmt.Errorf("query authoritative message state: %w", err)
	}
	return &m, nil
}

// Sequences只读取分页定位列，正文统一由MessageCache读取并验证当前版本。
func (r *messageRepository) Sequences(ctx context.Context, convID uint64, cursor uint64, forward bool, limit uint32) ([]uint64, error) {
	var seqs []uint64
	q := r.db.WithContext(ctx).Table("message").Where("conv_id=? AND deleted_ts=0", convID)
	order := "msg_seq DESC"
	if forward {
		order = "msg_seq ASC"
		q = q.Where("msg_seq>?", cursor)
	} else if cursor > 0 {
		q = q.Where("msg_seq<?", cursor)
	}
	if err := q.Order(order).Limit(int(limit)).Pluck("msg_seq", &seqs).Error; err != nil {
		return nil, fmt.Errorf("query history message sequences: %w", err)
	}
	return seqs, nil
}

func (r *messageRepository) ListMetadata(ctx context.Context, convID uint64, before uint64, lower uint64, high uint64, limit int) ([]*dto.ListMessage, error) {
	var rows []*dto.ListMessage
	q := xmysql.UsePrimary(r.db).WithContext(ctx).Table("message").
		Select(messageMetadataColumns).
		Where("conv_id=? AND msg_seq>? AND msg_seq<=? AND deleted_ts=0", convID, lower, high)
	if before > 0 {
		q = q.Where("msg_seq<?", before)
	}
	if err := q.Order("msg_seq DESC").Limit(limit).Find(&rows).Error; err != nil {
		return nil, fmt.Errorf("query list message metadata: %w", err)
	}
	return rows, nil
}
func (r *messageRepository) FindListMessages(ctx context.Context, uid uint64, positions map[uint64]uint64) ([]*pb.MessagePreview, error) {
	var rows []*pb.MessagePreview
	if len(positions) == 0 {
		return rows, nil
	}
	pairs := make([][]any, 0, len(positions))
	for id, seq := range positions {
		pairs = append(pairs, []any{id, seq})
	}
	// 与 msgpolicy.ForViewer 一致。按实际接收人投影，收藏消息的接收人就是本人。
	// 合并卡片列表只显示类型，不读取整份快照；完整正文由历史消息接口返回。
	const columns = "conv_id,msg_seq,msg_type,CASE WHEN msg_type=? THEN NULL ELSE body END AS body,status,srv_ts,source,sender_uid," +
		"CASE WHEN conv_type=? AND receiver_uid<>? THEN '' ELSE sender_name END AS sender_name," +
		"sender_avatar,change_seq"
	if err := xmysql.UsePrimary(r.db).WithContext(ctx).Table("message").
		Select(columns, pb.MsgType_MSG_TYPE_MERGE_FORWARD, constant.ConversationTypePrivate, uid).
		Where("(conv_id,msg_seq) IN ? AND deleted_ts=0 AND status=0", pairs).
		Find(&rows).Error; err != nil {
		return nil, fmt.Errorf("query page preview messages: %w", err)
	}
	return rows, nil
}

func (r *messageRepository) FindListMetadata(ctx context.Context, convID uint64, seqs []uint64) ([]*dto.ListMessage, error) {
	var rows []*dto.ListMessage
	if len(seqs) == 0 {
		return rows, nil
	}
	if err := xmysql.UsePrimary(r.db).WithContext(ctx).Table("message").
		Select(messageMetadataColumns).
		Where("conv_id=? AND msg_seq IN ? AND deleted_ts=0", convID, seqs).
		Find(&rows).Error; err != nil {
		return nil, fmt.Errorf("query preview candidate metadata: %w", err)
	}
	return rows, nil
}

// HistoryMetadata preserves the raw candidate order, including recalled rows.
func (r *messageRepository) HistoryMetadata(ctx context.Context, convID uint64, cursor uint64, lower uint64, forward bool, limit int) ([]*dto.ListMessage, error) {
	var rows []*dto.ListMessage
	q := xmysql.UsePrimary(r.db).WithContext(ctx).Table("message").
		Select(messageMetadataColumns).
		Where("conv_id=? AND deleted_ts=0", convID)
	order := "msg_seq DESC"
	if forward {
		q = q.Where("msg_seq>?", max(cursor, lower))
		order = "msg_seq ASC"
	} else {
		if lower > 0 {
			q = q.Where("msg_seq>?", lower)
		}
		if cursor > 0 {
			q = q.Where("msg_seq<?", cursor)
		}
	}
	if err := q.Order(order).Limit(limit).Find(&rows).Error; err != nil {
		return nil, fmt.Errorf("query history metadata: %w", err)
	}
	return rows, nil
}

// HistoryMessages loads only the already authorized page positions, never an entire window of bodies.
func (r *messageRepository) HistoryMessages(ctx context.Context, convID uint64, seqs []uint64) ([]*pb.Message, error) {
	var rows []*pb.Message
	if len(seqs) == 0 {
		return rows, nil
	}
	if err := xmysql.UsePrimary(r.db).WithContext(ctx).Table("message").Select("conv_id,conv_type,msg_seq,srv_msg_id,cli_msg_id,root_seq,reply_seq,forward_parent_id,sender_uid,receiver_uid,sender_platform,sender_name,sender_avatar,source,msg_type,body,visibility_scope,unread_mode,status,sent_ts,srv_ts,ref_seq,change_seq").Where("conv_id=? AND msg_seq IN ? AND deleted_ts=0 AND status=0", convID, seqs).Find(&rows).Error; err != nil {
		return nil, fmt.Errorf("query history message bodies: %w", err)
	}
	return rows, nil
}

func (r *messageRepository) CreateManyTx(ctx context.Context, tx *gorm.DB, rows []*po.Message) error {
	if tx == nil {
		return xmysql.ErrNoTransaction
	}
	if len(rows) == 0 {
		return nil
	}
	if err := tx.WithContext(ctx).CreateInBatches(rows, messageWriteBatchSize).Error; err != nil {
		return fmt.Errorf("create message batch: %w", err)
	}
	return nil
}
