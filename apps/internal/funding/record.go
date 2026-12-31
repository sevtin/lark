package funding

import (
	"context"
	"errors"
	"google.golang.org/protobuf/proto"
	"gorm.io/gorm"
	"lark/domain/po"
	"lark/domain/repo"
	"lark/pkg/constant"
	"lark/pkg/fundingwire"
	event "lark/pkg/proto/pb_event"
	mq "lark/pkg/proto/pb_mq"
)

type Recorder struct{ outbox repo.WalletOutboxRepository }

func NewRecorder(outbox repo.WalletOutboxRepository) *Recorder { return &Recorder{outbox: outbox} }
func (r *Recorder) MessageTx(ctx context.Context, tx *gorm.DB, frame *mq.MQFundingEvent, now uint64) error {
	if err := fundingwire.Validate(frame); err != nil {
		return err
	}
	payload, err := fundingwire.Encode(frame, "funding")
	if err != nil {
		return err
	}
	f := frame
	return r.outbox.CreateTx(ctx, tx, &po.WalletOutbox{EventID: f.EventId, EventType: fundingwire.EventType(f), BizID: f.BizId, Payload: payload, CreatedTs: now})
}
func (r *Recorder) BalanceTx(ctx context.Context, tx *gorm.DB, eventID uint64, kind uint32, bizID uint64, uid uint64, version uint64, now uint64) error {
	bizType := constant.WalletBizRecharge
	if kind == constant.WalletEventWithdrawal {
		bizType = constant.WalletBizWithdrawal
	} else if kind != constant.WalletEventRecharge {
		return errors.New("unsupported wallet balance event")
	}
	body, err := proto.Marshal(&event.WalletChangedEvent{Uid: uid, BizType: bizType, BizId: bizID, WalletVer: version})
	if err != nil {
		return err
	}
	frame := &mq.MQEvent{TargetUids: []uint64{uid}, Event: &event.Event{EventId: eventID, CreatedTs: now, ActorType: event.ActorType_ACTOR_TYPE_USER, OperatorUid: uid, EventType: event.EventType_EVENT_TYPE_WALLET_CHANGED, Body: body}}
	payload, err := fundingwire.Encode(frame, "event")
	if err != nil {
		return err
	}
	return r.outbox.CreateTx(ctx, tx, &po.WalletOutbox{EventID: eventID, EventType: kind, BizID: bizID, Payload: payload, CreatedTs: now})
}
