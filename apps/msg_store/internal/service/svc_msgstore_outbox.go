package service

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"strconv"
	"time"

	"github.com/bytedance/sonic"
	"golang.org/x/sync/errgroup"
	"golang.org/x/sync/semaphore"
	"gorm.io/gorm"

	"lark/domain/po"
	"lark/pkg/common/xmysql"
	"lark/pkg/constant"
	"lark/pkg/msgpolicy"
	"lark/pkg/msgwire"
	mq "lark/pkg/proto/pb_mq"
	pb "lark/pkg/proto/pb_msg"
)

const (
	// outboxPollInterval 是消息发件箱轮询待投递事件的间隔。
	outboxPollInterval = 250 * time.Millisecond
	// outboxBatchTimeout 是处理一批发件箱任务的超时。
	outboxBatchTimeout = 10 * time.Second
	// outboxBatchSize 限制一次领取的发件箱事件数。
	outboxBatchSize = 20
	// outboxDispatchConcurrency 限制每个派发器同时访问缓存、数据库和 Kafka 的事件数。
	outboxDispatchConcurrency = 4
	// outboxMaxBatchesPerPoll 限制积压时一次轮询连续处理的批数。
	outboxMaxBatchesPerPoll = 4
	// outboxLeaseTokenBytes 是发件箱领取凭证所用的随机字节数。
	outboxLeaseTokenBytes = 16
	// messageCacheSecondDeleteDelay 是消息正文缓存第二次删除的延迟。
	messageCacheSecondDeleteDelay = 500 * time.Millisecond
)

func (s *Store) runOutbox(ctx context.Context) {
	ticker := time.NewTicker(outboxPollInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			err := s.drainOutbox(ctx)
			if err != nil && ctx.Err() == nil {
				slog.Error("message outbox retry", "error", err)
			}
		}
	}
}

func (s *Store) drainOutbox(ctx context.Context) error {
	for range outboxMaxBatchesPerPoll {
		if err := ctx.Err(); err != nil {
			return err
		}
		batchCtx, cancel := context.WithTimeout(ctx, outboxBatchTimeout)
		size, err := s.dispatchBatch(batchCtx)
		cancel()
		if err != nil {
			return err
		}
		if size < outboxBatchSize {
			break
		}
	}
	return nil
}

func (s *Store) dispatchBatch(ctx context.Context) (int, error) {
	started := time.Now()
	var tokenBytes [outboxLeaseTokenBytes]byte
	if _, err := io.ReadFull(s.leaseRandom, tokenBytes[:]); err != nil {
		return 0, fmt.Errorf("generate outbox lease token: %w", err)
	}
	token := string(tokenBytes[:])
	tx, err := xmysql.BeginTx(ctx, s.DB)
	if err != nil {
		return 0, fmt.Errorf("begin outbox lease transaction: %w", err)
	}
	defer xmysql.Rollback(tx)
	pending, err := s.Outbox.ClaimTx(ctx, tx, token, uint64(s.nowMillis()), outboxBatchSize)
	if err != nil {
		return 0, err
	}
	if err := xmysql.Commit(tx); err != nil {
		return 0, fmt.Errorf("commit outbox leases: %w", err)
	}
	claimedAt := time.Now()
	// 已领取的事件均已提交。同批编辑和撤回从同一截止时间计算二次删除。
	if err := s.dispatchPending(ctx, pending, token, claimedAt); err != nil {
		return 0, err
	}
	if len(pending) > 0 {
		slog.DebugContext(ctx, "message outbox batch dispatched",
			"events", len(pending), "claim_duration", claimedAt.Sub(started), "dispatch_duration", time.Since(claimedAt))
	}
	return len(pending), nil
}

// 个人通知和会话事件均按通知里的 Kafka 分区键分组，组内保留领取顺序。
func (s *Store) dispatchPending(ctx context.Context, pending []*po.MessageOutbox, token string, claimedAt time.Time) error {
	if len(pending) == 0 {
		return nil
	}
	groups, decodeErr := groupPendingNotifications(pending)

	// 坏记录的会话未知，只处理其前缀。派发失败只停止对应会话，其他会话继续确认。
	// goroutine 数不超过领取批大小，等待延迟二删不占用 I/O 名额。
	var jobs errgroup.Group
	slots := semaphore.NewWeighted(outboxDispatchConcurrency)
	for _, notices := range groups {
		jobs.Go(func() error {
			for _, notice := range notices {
				if err := s.dispatchNotification(ctx, notice, token, claimedAt, slots); err != nil {
					return fmt.Errorf("dispatch outbox event %d: %w", notice.EventId, err)
				}
			}
			return nil
		})
	}
	return errors.Join(decodeErr, jobs.Wait())
}

// 只保留首条坏记录之前的通知，确保已领取的有效前缀仍可派发。
func groupPendingNotifications(pending []*po.MessageOutbox) (map[uint64][]*mq.MsgNotification, error) {
	groups := make(map[uint64][]*mq.MsgNotification)
	for _, row := range pending {
		if row.Payload == nil {
			return groups, fmt.Errorf("outbox event %d has no notification payload", row.EventId)
		}
		notice := new(mq.MsgNotification)
		if err := sonic.UnmarshalString(*row.Payload, notice); err != nil {
			return groups, fmt.Errorf("decode outbox event %d: %w", row.EventId, err)
		}
		if notice.ConvId == 0 || notice.EventId != row.EventId {
			return groups, fmt.Errorf("invalid notification identity for outbox event %d", row.EventId)
		}
		groups[notice.ConvId] = append(groups[notice.ConvId], notice)
	}
	return groups, nil
}

func (s *Store) dispatchNotification(ctx context.Context, notice *mq.MsgNotification, token string, claimedAt time.Time, slots *semaphore.Weighted) error {
	started := time.Now()
	invalidate := notice.Code == 0 && (notice.Operation == pb.MsgOperation_MSG_OPERATION_UPDATE || notice.Operation == pb.MsgOperation_MSG_OPERATION_RECALL)
	if invalidate {
		if delay := time.Until(claimedAt.Add(messageCacheSecondDeleteDelay)); delay > 0 {
			timer := time.NewTimer(delay)
			defer timer.Stop()
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-timer.C:
			}
		}
	}
	if err := slots.Acquire(ctx, 1); err != nil {
		return err
	}
	defer slots.Release(1)
	ready := time.Now()
	if invalidate {
		target := notice.MsgSeq
		if notice.RefSeq > 0 {
			target = notice.RefSeq
		}
		if err := s.MessageCache.Delete(ctx, notice.ConvId, target); err != nil {
			return err
		}
	}
	message, err := s.loadNotificationMessage(ctx, notice)
	if err != nil {
		return err
	}
	envelopes, err := notificationViews(notice, message)
	if err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	prepared := time.Now()
	key := strconv.FormatUint(notice.ConvId, 10)
	for _, envelope := range envelopes {
		if _, _, err := s.producer.EnQueue(envelope, key); err != nil {
			return err
		}
	}
	published := time.Now()
	if err := s.Outbox.Ack(ctx, notice.EventId, token, uint64(s.nowMillis())); err != nil {
		return err
	}
	if slog.Default().Enabled(ctx, slog.LevelDebug) {
		slog.DebugContext(ctx, "message outbox event confirmed",
			"operation", notice.Operation, "invalidate", invalidate,
			"wait_duration", ready.Sub(started), "prepare_duration", prepared.Sub(ready),
			"broker_duration", published.Sub(prepared),
			"ack_duration", time.Since(published), "since_claim", time.Since(claimedAt))
	}
	return nil
}

func (s *Store) loadNotificationMessage(ctx context.Context, notice *mq.MsgNotification) (*pb.Message, error) {
	if notice.Uid != 0 || notice.MsgSeq == 0 {
		return nil, nil
	}
	message, err := s.Messages.Get(ctx, notice.ConvId, notice.MsgSeq)
	if err != nil {
		return nil, err
	}
	if message == nil || message.ConvId != notice.ConvId || message.MsgSeq != notice.MsgSeq {
		return nil, errors.New("outbox message position mismatch")
	}
	if message.ConvType == constant.ConversationTypePrivate {
		notice.VisibilityScope = msgpolicy.VisibilityAllMembers
		notice.VisibleUids = nil
		message.VisibilityScope = msgpolicy.VisibilityAllMembers
		return message, nil
	}
	// 操作提示也携带正文，外层范围必须与落库消息一致。
	if notice.VisibilityScope != message.VisibilityScope {
		return nil, errors.New("outbox visibility does not match stored message")
	}
	if notice.VisibilityScope == msgpolicy.VisibilityAllMembers {
		return message, nil
	}
	rules, err := s.Rules.List(ctx, notice.ConvId, notice.MsgSeq)
	if err != nil {
		return nil, err
	}
	notice.VisibleUids = nil
	for _, rule := range rules {
		notice.VisibleUids = append(notice.VisibleUids, rule.Uid)
	}
	return message, nil
}

func (s *Store) enqueueNotification(ctx context.Context, tx *gorm.DB, notice *mq.MsgNotification, payload string) error {
	streamType := uint32(1)
	streamID := notice.ConvId
	eventSeq := notice.EventSeq
	if notice.Uid > 0 {
		streamType = 4
		streamID = uint64(notice.Uid)
		eventSeq = notice.EventId
	}
	return s.Outbox.CreateTx(ctx, tx, &po.MessageOutbox{EventId: notice.EventId, StreamType: streamType, StreamId: streamID, EventSeq: eventSeq, Payload: &payload, CreatedTs: uint64(s.nowMillis())})
}

// 私聊的原消息及操作提示中嵌套的消息都只向接收人展示备注。
// 两份投递都确认后才确认同一个 outbox 事件，重试复用各自的消息 ID。
func notificationViews(notice *mq.MsgNotification, message *pb.Message) ([]*mq.MQMessage, error) {
	envelope, err := msgwire.Notification(notice, message)
	if err != nil {
		return nil, err
	}
	if message == nil || message.ConvType != constant.ConversationTypePrivate || message.SenderUid == 0 || message.SenderName == "" || message.SenderUid == message.ReceiverUid {
		return []*mq.MQMessage{envelope}, nil
	}
	if message.ReceiverUid == 0 || len(envelope.TargetUids) != 0 {
		return nil, errors.New("invalid private sender snapshot audience")
	}
	for _, uid := range envelope.ExcludedUids {
		if uid == int64(message.SenderUid) {
			envelope.TargetUids = []int64{int64(message.ReceiverUid)}
			return []*mq.MQMessage{envelope}, nil
		}
	}
	own, err := msgwire.Notification(notice, msgpolicy.ForViewer(message, message.SenderUid))
	if err != nil {
		return nil, err
	}
	own.MsgId += ":sender"
	own.TargetUids = []int64{int64(message.SenderUid)}
	envelope.TargetUids = []int64{int64(message.ReceiverUid)}
	return []*mq.MQMessage{own, envelope}, nil
}
