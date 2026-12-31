package funding

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"strconv"
	"time"

	"golang.org/x/sync/errgroup"
	"google.golang.org/protobuf/proto"
	"gorm.io/gorm"
	"lark/domain/repo"
	"lark/pkg/common/xmysql"
	"lark/pkg/constant"
	"lark/pkg/fundingwire"
	dto "lark/pkg/proto/dto_wallet"
	event "lark/pkg/proto/pb_event"
	mq "lark/pkg/proto/pb_mq"
)

const (
	fundingOutboxBatch       = 20
	fundingOutboxConcurrency = 4
	fundingOutboxLease       = 30 * time.Second
	fundingOutboxPoll        = 250 * time.Millisecond
)

type TopicPublisher interface {
	EnQueueTopic(topic string, message proto.Message, key string) (int32, int64, error)
}
type Dispatcher struct {
	db        *gorm.DB
	records   repo.WalletOutboxRepository
	publisher TopicPublisher
	random    io.Reader
	clock     func(context.Context, *gorm.DB) (uint64, error)
}

func NewDispatcher(db *gorm.DB, records repo.WalletOutboxRepository, publisher TopicPublisher) *Dispatcher {
	return &Dispatcher{db: db, records: records, publisher: publisher, random: rand.Reader, clock: xmysql.NowMillis}
}
func (d *Dispatcher) Run(ctx context.Context, eventTypes []uint32) {
	ticker := time.NewTicker(fundingOutboxPoll)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			if err := d.DispatchOnce(ctx, eventTypes); err != nil && ctx.Err() == nil {
				slog.Error("funding event dispatch requires retry", "error", err)
			}
		}
	}
}
func (d *Dispatcher) DispatchOnce(ctx context.Context, eventTypes []uint32) error {
	var token [16]byte
	if _, err := io.ReadFull(d.random, token[:]); err != nil {
		return err
	}
	tx, err := xmysql.BeginTx(ctx, d.db)
	if err != nil {
		return err
	}
	defer xmysql.Rollback(tx)
	now, err := d.clock(ctx, tx)
	if err != nil {
		return err
	}
	rows, err := d.records.ClaimTx(ctx, tx, eventTypes, token[:], now, now+uint64(fundingOutboxLease.Milliseconds()), fundingOutboxBatch)
	if err != nil {
		return err
	}
	if err := xmysql.Commit(tx); err != nil {
		return err
	}
	var jobs errgroup.Group
	jobs.SetLimit(fundingOutboxConcurrency)
	for _, row := range rows {
		jobs.Go(func() error {
			if err := ctx.Err(); err != nil {
				return err
			}
			topic, message, key, err := dispatchEnvelope(row)
			if err != nil {
				saveErr := d.records.Retry(ctx, row.EventId, token[:], now, true)
				slog.Error("funding event paused; immutable payload is invalid", "event_id", row.EventId, "error", err)
				return errors.Join(err, saveErr)
			}
			_, _, err = d.publisher.EnQueueTopic(topic, message, key)
			posted, clockErr := d.clock(ctx, xmysql.UsePrimary(d.db))
			if clockErr != nil {
				return errors.Join(err, clockErr)
			}
			if err != nil {
				return errors.Join(err, d.records.Retry(ctx, row.EventId, token[:], RetryAt(posted, row.Attempts, row.EventId), false))
			}
			return d.records.Ack(ctx, row.EventId, token[:], posted)
		})
	}
	return jobs.Wait()
}
func dispatchEnvelope(row *dto.WalletOutboxState) (string, proto.Message, string, error) {
	if row.EventType == constant.WalletEventRecharge || row.EventType == constant.WalletEventWithdrawal {
		frame := new(mq.MQEvent)
		if err := fundingwire.Decode(row.Payload, frame, "event"); err != nil {
			return "", nil, "", err
		}
		if frame.Event == nil || frame.Event.EventId != row.EventId || frame.Event.EventType != event.EventType_EVENT_TYPE_WALLET_CHANGED || len(frame.TargetUids) != 1 {
			return "", nil, "", errors.New("invalid wallet balance event route")
		}
		body := new(event.WalletChangedEvent)
		if err := proto.Unmarshal(frame.Event.Body, body); err != nil {
			return "", nil, "", err
		}
		expected := constant.WalletBizRecharge
		if row.EventType == constant.WalletEventWithdrawal {
			expected = constant.WalletBizWithdrawal
		}
		if body.Uid == 0 || body.Uid != frame.TargetUids[0] || body.BizId != row.BizId || body.BizType != expected || body.WalletVer == 0 {
			return "", nil, "", errors.New("wallet balance event identity mismatch")
		}
		return constant.KafkaTopicEvent, frame, strconv.FormatUint(row.EventId, 10), nil
	}
	frame := new(mq.MQFundingEvent)
	if err := fundingwire.Decode(row.Payload, frame, "funding"); err != nil {
		return "", nil, "", err
	}
	if err := fundingwire.Validate(frame); err != nil {
		return "", nil, "", err
	}
	if frame.EventId != row.EventId || frame.BizId != row.BizId || fundingwire.EventType(frame) != row.EventType {
		return "", nil, "", fmt.Errorf("funding outbox identity mismatch")
	}
	return constant.KafkaTopicMsgFunding, frame, strconv.FormatUint(frame.Conversation.ConvId, 10), nil
}
