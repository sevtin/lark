package service

import (
	"context"
	"errors"

	"github.com/bytedance/sonic"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"gorm.io/gorm"

	"lark/domain/po"
	"lark/pkg/common/xmysql"
	"lark/pkg/common/xsnowflake"
	"lark/pkg/constant"
	"lark/pkg/msgpolicy"
	"lark/pkg/msgwire"
	mq "lark/pkg/proto/pb_mq"
)

func (s *Store) recordRejection(ctx context.Context, req msgpolicy.Request, operation string, uuid string, hash string, memberVer uint64, cause error) error {
	tx, err := xmysql.BeginTx(ctx, s.DB)
	if err != nil {
		return err
	}
	defer xmysql.Rollback(tx)
	if _, err := s.Heads.LockTx(ctx, tx, req.GetConvId()); err != nil {
		return err
	}
	previous, err := s.Receipts.GetTx(ctx, tx, uint64(req.GetUid()), operation, uuid)
	if err == nil {
		if previous.RequestHash != hash || previous.ConvId != req.GetConvId() {
			return status.Error(codes.AlreadyExists, "request UUID conflict")
		}
		return nil
	}
	if !errors.Is(err, gorm.ErrRecordNotFound) {
		return err
	}
	resultCode := constant.MSG_RESULT_CONFLICT
	if status.Code(cause) == codes.NotFound {
		resultCode = constant.MSG_RESULT_NOT_FOUND
	}
	notice := &mq.MsgNotification{
		MemberVer:   memberVer,
		EventId:     uint64(xsnowflake.NewSnowflakeID()),
		ConvId:      req.GetConvId(),
		Uid:         req.GetUid(),
		ActorUid:    req.GetUid(),
		Operation:   msgwire.OperationType(operation),
		RequestUuid: uuid,
		Code:        resultCode,
		Msg:         status.Convert(cause).Message(),
	}
	result, err := sonic.MarshalString(notice)
	if err != nil {
		return err
	}
	if err := s.Receipts.CreateTx(ctx, tx, &po.MessageRequestReceipt{
		SenderUid:   uint64(req.GetUid()),
		Operation:   operation,
		RequestUuid: uuid,
		ConvId:      req.GetConvId(),
		RequestHash: hash,
		ResultCode:  notice.Code,
		ResultMsg:   notice.Msg,
		MsgSeq:      notice.MsgSeq,
		SrvMsgId:    notice.SrvMsgId,
	}); err != nil {
		return err
	}
	if err := s.enqueueNotification(ctx, tx, notice, result); err != nil {
		return err
	}
	return xmysql.Commit(tx)
}
