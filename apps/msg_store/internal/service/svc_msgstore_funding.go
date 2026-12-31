package service

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"time"

	"github.com/IBM/sarama"
	"github.com/bytedance/sonic"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"gorm.io/gorm"

	"google.golang.org/protobuf/proto"
	"lark/domain/po"
	"lark/pkg/common/xmysql"
	"lark/pkg/common/xsnowflake"
	"lark/pkg/constant"
	"lark/pkg/fundingwire"
	"lark/pkg/msgpolicy"
	mq "lark/pkg/proto/pb_mq"
	pb "lark/pkg/proto/pb_msg"
)

const fundingReceiptOperation = "fund_event"
const fundingConsumerConcurrency = 4

func (s *Store) consumeFunding(ctx context.Context, topic string, record *sarama.ConsumerMessage) error {
	if topic != constant.KafkaTopicMsgFunding {
		return errors.New("unexpected funding event topic")
	}
	envelope := new(mq.MQFundingEvent)
	if err := proto.Unmarshal(record.Value, envelope); err != nil {
		return fmt.Errorf("decode committed funding event: %w", err)
	}
	if err := fundingwire.Validate(envelope); err != nil {
		return fmt.Errorf("invalid committed funding event: %w", err)
	}
	if string(record.Key) != strconv.FormatUint(envelope.Conversation.ConvId, 10) {
		return errors.New("funding conversation key mismatch")
	}
	select {
	case s.fundingSlots <- struct{}{}:
		defer func() { <-s.fundingSlots }()
	case <-ctx.Done():
		return ctx.Err()
	}
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		attempt, cancel := context.WithTimeout(ctx, commandApplyTimeout)
		err := s.ApplyFunding(attempt, envelope)
		cancel()
		if err == nil {
			return nil
		}
		if status.Code(err) == codes.AlreadyExists || status.Code(err) == codes.FailedPrecondition {
			return err
		}
		timer := time.NewTimer(commandRetryDelay)
		select {
		case <-ctx.Done():
			timer.Stop()
			return ctx.Err()
		case <-timer.C:
		}
	}
}

// ApplyFunding仅持久化已经提交的事实，不调用资金服务，也不重做资金操作。
func (s *Store) ApplyFunding(ctx context.Context, envelope *mq.MQFundingEvent) error {
	hash, err := fundingwire.Hash(envelope)
	if err != nil {
		return err
	}
	f := envelope
	m, err := fundingwire.Message(envelope)
	if err != nil {
		return err
	}
	tx, err := xmysql.BeginTx(ctx, s.DB)
	if err != nil {
		return fmt.Errorf("begin funding message: %w", err)
	}
	defer xmysql.Rollback(tx)
	head, err := s.Heads.LockTx(ctx, tx, m.ConvId)
	if err != nil {
		return err
	}
	epoch, err := s.State.EpochTx(ctx, tx)
	if err != nil {
		return err
	}
	if epoch != f.ServerEpoch {
		return status.Error(codes.FailedPrecondition, "funding notification epoch changed; preserve original event for reconciliation")
	}
	receipt, err := s.Receipts.GetTx(ctx, tx, 0, fundingReceiptOperation, f.RequestUuid)
	if err == nil {
		if receipt.ConvId != m.ConvId || receipt.RequestHash != hash {
			return status.Error(codes.AlreadyExists, "funding event identity has different immutable content")
		}
		return nil
	}
	if !errors.Is(err, gorm.ErrRecordNotFound) {
		return err
	}
	seq, event, err := s.allocateSequences(ctx, head, true)
	if err != nil {
		return err
	}
	row := &po.Message{
		ConvId: m.ConvId, ConvType: m.ConvType, MsgSeq: seq, SrvMsgId: uint64(xsnowflake.NewSnowflakeID()),
		SenderUid: m.SenderUid, ReceiverUid: m.ReceiverUid, SenderPlatform: m.SenderPlatform,
		SenderName: m.SenderName, SenderAvatar: m.SenderAvatar, Source: uint32(m.Source),
		MsgType: uint32(m.MsgType), Body: string(m.Body), UnreadMode: msgpolicy.UnreadNone,
		VisibilityScope: m.VisibilityScope, SentTs: m.SentTs, SrvTs: uint64(s.nowMillis()), ChangeSeq: event,
	}
	if fundingwire.EventType(f) == constant.WalletEventEnvelopePay || fundingwire.EventType(f) == constant.WalletEventTransferPay {
		row.UnreadMode = msgpolicy.UnreadAllVisible
	}
	if err := s.Messages.CreateTx(ctx, tx, row); err != nil {
		return err
	}
	audience := fundingwire.Audience(f)
	var rules []po.MessageUserRule
	for _, uid := range audience {
		rules = append(rules, po.MessageUserRule{ConvId: m.ConvId, MsgSeq: seq, Uid: uid})
	}
	if len(rules) > 0 {
		if err := s.Rules.CreateManyTx(ctx, tx, rules); err != nil {
			return err
		}
	}
	if err := s.appendMessageState(ctx, tx, head, row, rules); err != nil {
		return err
	}
	if err := s.advanceHead(ctx, tx, head, event); err != nil {
		return err
	}
	if err := s.Changes.CreateTx(ctx, tx, &po.MessageChange{ConvId: m.ConvId, EventSeq: event, MsgSeq: seq, Created: true}); err != nil {
		return err
	}
	if err := s.SyncPending.EnqueueTx(ctx, tx, 0, m.ConvId); err != nil {
		return err
	}
	if err := s.Receipts.CreateTx(ctx, tx, &po.MessageRequestReceipt{SenderUid: 0, Operation: fundingReceiptOperation, RequestUuid: f.RequestUuid, ConvId: m.ConvId, RequestHash: hash, MsgSeq: seq, SrvMsgId: row.SrvMsgId}); err != nil {
		return err
	}
	notice := &mq.MsgNotification{VisibilityScope: row.VisibilityScope, VisibleUids: audience, EventId: uint64(xsnowflake.NewSnowflakeID()), ConvId: m.ConvId, EventSeq: event, MsgSeq: seq, SrvMsgId: row.SrvMsgId, Operation: pb.MsgOperation_MSG_OPERATION_SEND, RequestUuid: f.RequestUuid, MemberVer: envelope.Conversation.MemberVer}
	payload, err := sonic.MarshalString(notice)
	if err != nil {
		return err
	}
	if err := s.enqueueNotification(ctx, tx, notice, payload); err != nil {
		return err
	}
	if err := xmysql.Commit(tx); err != nil {
		return fmt.Errorf("commit funding message: %w", err)
	}
	return nil
}
