package repo

import (
	"context"
	"fmt"

	"gorm.io/gorm"

	"lark/domain/po"
	"lark/pkg/common/xmysql"
)

type MessageRequestReceiptRepository interface {
	FindForwardTx(ctx context.Context, tx *gorm.DB, uid uint64, requestUUIDs []string) (map[string]*po.MessageRequestReceipt, error)
	CreateManyTx(ctx context.Context, tx *gorm.DB, rows []*po.MessageRequestReceipt) error
	Get(ctx context.Context, uid uint64, operation string, requestUUID string) (*po.MessageRequestReceipt, error)
	GetTx(ctx context.Context, tx *gorm.DB, uid uint64, operation string, requestUUID string) (*po.MessageRequestReceipt, error)
	CreateTx(ctx context.Context, tx *gorm.DB, data *po.MessageRequestReceipt) error
}
type messageRequestReceiptRepository struct{ db *gorm.DB }

func NewMessageRequestReceiptRepository(db *gorm.DB) MessageRequestReceiptRepository {
	return &messageRequestReceiptRepository{db: db}
}

const messageReceiptColumns = "sender_uid,operation,request_uuid,conv_id,request_hash,result_code,result_msg,msg_seq,srv_msg_id"

func (r *messageRequestReceiptRepository) GetTx(ctx context.Context, tx *gorm.DB, uid uint64, operation string, requestUUID string) (*po.MessageRequestReceipt, error) {
	if tx == nil {
		return nil, xmysql.ErrNoTransaction
	}
	var data po.MessageRequestReceipt
	err := tx.WithContext(ctx).
		Select(messageReceiptColumns).
		Where("sender_uid=? AND operation=? AND request_uuid=?", uid, operation, requestUUID).
		Take(&data).Error
	if err != nil {
		return nil, fmt.Errorf("query message receipt: %w", err)
	}
	return &data, nil
}
func (r *messageRequestReceiptRepository) CreateTx(ctx context.Context, tx *gorm.DB, data *po.MessageRequestReceipt) error {
	if tx == nil {
		return xmysql.ErrNoTransaction
	}
	if err := tx.WithContext(ctx).Omit("CreatedAt").Create(data).Error; err != nil {
		return fmt.Errorf("create message receipt: %w", err)
	}
	return nil
}

func (r *messageRequestReceiptRepository) Get(ctx context.Context, uid uint64, operation string, requestUUID string) (*po.MessageRequestReceipt, error) {
	var data po.MessageRequestReceipt
	err := xmysql.UsePrimary(r.db).WithContext(ctx).
		Select(messageReceiptColumns).
		Where("sender_uid=? AND operation=? AND request_uuid=?", uid, operation, requestUUID).
		Take(&data).Error
	if err != nil {
		return nil, fmt.Errorf("query completed message request: %w", err)
	}
	return &data, nil
}

func (r *messageRequestReceiptRepository) CreateManyTx(ctx context.Context, tx *gorm.DB, rows []*po.MessageRequestReceipt) error {
	if tx == nil {
		return xmysql.ErrNoTransaction
	}
	if len(rows) == 0 {
		return nil
	}
	if err := tx.WithContext(ctx).Omit("CreatedAt").CreateInBatches(rows, messageWriteBatchSize).Error; err != nil {
		return fmt.Errorf("create message_request_receipt batch: %w", err)
	}
	return nil
}

// FindForwardTx 在调用方锁定所有目标会话后读取当前批次回执。
func (r *messageRequestReceiptRepository) FindForwardTx(ctx context.Context, tx *gorm.DB, uid uint64, requestUUIDs []string) (map[string]*po.MessageRequestReceipt, error) {
	if tx == nil {
		return nil, xmysql.ErrNoTransaction
	}
	result := make(map[string]*po.MessageRequestReceipt, len(requestUUIDs))
	if len(requestUUIDs) == 0 {
		return result, nil
	}
	var rows []*po.MessageRequestReceipt
	if err := tx.WithContext(ctx).Select("sender_uid,operation,request_uuid,conv_id,request_hash,result_code").Where("sender_uid=? AND operation='forward' AND request_uuid IN ?", uid, requestUUIDs).Find(&rows).Error; err != nil {
		return nil, fmt.Errorf("read batch forward receipts: %w", err)
	}
	for _, row := range rows {
		result[row.RequestUuid] = row
	}
	return result, nil
}
