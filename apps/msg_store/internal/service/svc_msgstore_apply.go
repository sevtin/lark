package service

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/bytedance/sonic"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"gorm.io/gorm"

	"lark/domain/po"
	"lark/pkg/common/xmysql"
	"lark/pkg/common/xsnowflake"
	"lark/pkg/msgpolicy"
	"lark/pkg/msgwire"
	mq "lark/pkg/proto/pb_mq"
	pb "lark/pkg/proto/pb_msg"
)

// Apply is retried with the same command until its outcome and notification commit.
func (s *Store) Apply(ctx context.Context, command *mq.MsgCommand) error {
	req, operation, uuid := msgpolicy.RequestOf(command)
	if req == nil {
		return errors.New("missing MQ operation")
	}
	hash, err := msgpolicy.RequestHash(req)
	if err != nil {
		return err
	}
	var recipients sendRecipients
	if send := command.GetSend(); send != nil {
		recipients = prepareSendRecipients(send, command.ConvType)
	}
	// 编辑、撤回先预删再开事务，避免 Redis I/O 占用数据库连接和会话锁。
	var invalidateDuration time.Duration
	if target, ok := req.(interface{ GetMsgSeq() uint64 }); ok && (operation == "update" || operation == "recall") {
		invalidateStarted := time.Now()
		if err := s.MessageCache.Delete(ctx, req.GetConvId(), target.GetMsgSeq()); err != nil {
			return s.resolveInvalidationFailure(ctx, req, operation, uuid, hash, err)
		}
		invalidateDuration = time.Since(invalidateStarted)
	}
	started := time.Now()
	tx, err := xmysql.BeginTx(ctx, s.DB)
	if err != nil {
		return fmt.Errorf("begin command transaction: %w", err)
	}
	defer xmysql.Rollback(tx)
	lockStarted := time.Now()
	head, err := s.Heads.LockTx(ctx, tx, req.GetConvId())
	if err != nil {
		return err
	}
	if !command.SystemTip {
		epoch, err := s.State.EpochTx(ctx, tx)
		if err != nil {
			return fmt.Errorf("read command execution epoch: %w", err)
		}
		if req.GetExpectedServerEpoch() != epoch {
			// A command from a replaced database must never modify new data or enter its
			// idempotency namespace. Result lookup reports the epoch mismatch to clients.
			return nil
		}
	}
	lockedAt := time.Now()
	receipt, err := s.Receipts.GetTx(ctx, tx, uint64(req.GetUid()), operation, uuid)
	if err == nil {
		return checkCommandReceipt(receipt, req.GetConvId(), hash)
	}
	if !errors.Is(err, gorm.ErrRecordNotFound) {
		return err
	}
	notice, readAdvanced, err := s.applyOperation(ctx, tx, head, command, recipients)
	if err != nil {
		code := status.Code(err)
		if code != codes.NotFound && code != codes.FailedPrecondition && code != codes.AlreadyExists {
			return err
		}
		// Roll back all partial writes, then durably record the rejected command.
		if rollbackErr := xmysql.Rollback(tx); rollbackErr != nil {
			return rollbackErr
		}
		return s.recordRejection(ctx, req, operation, uuid, hash, command.MemberVer, err)
	}
	if err := s.recordChanges(ctx, tx, head, command, notice); err != nil {
		return err
	}
	notice.MemberVer = command.MemberVer
	notice.EventId = uint64(xsnowflake.NewSnowflakeID())
	notice.ConvId = req.GetConvId()
	notice.Operation = msgwire.OperationType(operation)
	notice.RequestUuid = uuid
	notice.ActorUid = req.GetUid()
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
	if operation != "mark_read" {
		if err := s.SyncPending.EnqueueTx(ctx, tx, uint64(notice.Uid), req.GetConvId()); err != nil {
			return fmt.Errorf("enqueue message list change: %w", err)
		}
	}
	commitStarted := time.Now()
	if err := xmysql.Commit(tx); err != nil {
		return fmt.Errorf("commit message command: %w", err)
	}
	committedAt := time.Now()
	if readAdvanced {
		s.notifyDirectRead(ctx, command, notice.MsgSeq)
	}
	slog.DebugContext(ctx, "message command committed", "operation", operation,
		"begin_duration", lockStarted.Sub(started), "lock_wait_duration", lockedAt.Sub(lockStarted),
		"invalidate_duration", invalidateDuration,
		"locked_duration", committedAt.Sub(lockedAt), "commit_duration", committedAt.Sub(commitStarted))
	return nil
}

func (s *Store) applyOperation(ctx context.Context, tx *gorm.DB, head *po.MessageCommitHead, command *mq.MsgCommand, recipients sendRecipients) (*mq.MsgNotification, bool, error) {
	var notice *mq.MsgNotification
	var err error
	switch v := command.Operation.(type) {
	case *mq.MsgCommand_Send:
		notice, err = s.send(ctx, tx, head, command, recipients)
	case *mq.MsgCommand_MarkRead:
		return s.markRead(ctx, tx, head, v.MarkRead)
	case *mq.MsgCommand_Recall:
		notice, err = s.recall(ctx, tx, head, v.Recall)
	case *mq.MsgCommand_Update:
		notice, err = s.update(ctx, tx, head, v.Update)
	case *mq.MsgCommand_Delete:
		notice, err = s.deleteMessage(ctx, tx, head, v.Delete)
	case *mq.MsgCommand_Pin:
		notice, err = s.pin(ctx, tx, head, v.Pin)
	case *mq.MsgCommand_Unpin:
		notice, err = s.unpin(ctx, tx, head, v.Unpin)
	case *mq.MsgCommand_Forward:
		notice, err = s.forward(ctx, tx, head, command, v.Forward)
	default:
		return nil, false, status.Error(codes.InvalidArgument, "unknown message operation")
	}
	return notice, false, err
}

// lockMessage reads committed state under the conversation write lock.
// Authorization was completed by msg; revoked state remains a write invariant.
func (s *Store) lockMessage(ctx context.Context, tx *gorm.DB, convID uint64, seq uint64) (*pb.Message, error) {
	m, err := s.Messages.GetTx(ctx, tx, convID, seq)
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, status.Error(codes.NotFound, "消息不存在")
	}
	if err != nil {
		return nil, err
	}
	if m.Status != pb.MsgStatus_MSG_STATUS_NORMAL {
		return nil, status.Error(codes.FailedPrecondition, "消息已撤回")
	}
	return m, nil
}

// 只在预删失败时查询终态，避免 Redis 故障阻塞已处理或已过期的命令。
func (s *Store) resolveInvalidationFailure(ctx context.Context, req msgpolicy.Request, operation, uuid, hash string, cause error) error {
	epoch, err := s.State.Epoch(ctx)
	if err != nil {
		return fmt.Errorf("read command execution epoch: %w", err)
	}
	if req.GetExpectedServerEpoch() != epoch {
		return nil
	}
	receipt, err := s.Receipts.Get(ctx, uint64(req.GetUid()), operation, uuid)
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return fmt.Errorf("invalidate message before mutation: %w", cause)
	}
	if err != nil {
		return err
	}
	return checkCommandReceipt(receipt, req.GetConvId(), hash)
}

func checkCommandReceipt(receipt *po.MessageRequestReceipt, convID uint64, hash string) error {
	if receipt.RequestHash != hash || receipt.ConvId != convID {
		return status.Error(codes.AlreadyExists, "request UUID reused with different payload")
	}
	return nil
}
