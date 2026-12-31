package service

import (
	"context"
	"log/slog"

	"lark/pkg/constant"
	event "lark/pkg/proto/pb_event"
	mq "lark/pkg/proto/pb_mq"
)

// notifyDirectRead is a best-effort side effect after the read transaction commits.
func (s *Store) notifyDirectRead(ctx context.Context, command *mq.MsgCommand, readSeq uint64) {
	req := command.GetMarkRead()
	if req == nil || command.ConvType != constant.ConversationTypePrivate || command.ReceiverUid == 0 || command.ReceiverUid == uint64(req.Uid) {
		return
	}
	body := &event.DirectReadEvent{ConvId: req.ConvId, Uid: uint64(req.Uid), ReadSeq: readSeq}
	if err := s.events.Send(ctx, []uint64{command.ReceiverUid}, uint64(req.Uid), event.EventType_EVENT_TYPE_DIRECT_READ, body); err != nil {
		slog.ErrorContext(ctx, "publish private read receipt", "conv_id", req.ConvId, "error", err)
	}
}
