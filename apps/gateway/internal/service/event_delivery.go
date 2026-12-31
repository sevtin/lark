package service

import (
	"context"
	"fmt"
	"math"

	"github.com/bytedance/sonic"

	"lark/apps/gateway/internal/ws"
	mq "lark/pkg/proto/pb_mq"
)

type WebSocketEventDelivery struct{ sender messageSender }

func NewWebSocketEventDelivery(server *ws.Server) *WebSocketEventDelivery {
	return &WebSocketEventDelivery{sender: server}
}

// DeliverEvent 仅下发事件，MQ接收人名单不发给客户端。
func (d *WebSocketEventDelivery) DeliverEvent(ctx context.Context, message *mq.MQEvent) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if message == nil || message.Event == nil || len(message.TargetUids) == 0 {
		return fmt.Errorf("invalid websocket event or recipients")
	}
	targets := make([]int64, 0, len(message.TargetUids))
	for _, uid := range message.TargetUids {
		if uid == 0 || uid > math.MaxInt64 {
			return fmt.Errorf("websocket event recipient is outside the supported UID range")
		}
		targets = append(targets, int64(uid))
	}
	payload, err := sonic.Marshal(message.Event)
	if err != nil {
		return fmt.Errorf("encode websocket event: %w", err)
	}
	online, queued, err := d.sender.SendToUsers(ctx, targets, payload)
	if err != nil {
		return fmt.Errorf("send websocket event: %w", err)
	}
	if queued < online {
		return fmt.Errorf("websocket event queues rejected %d of %d online platforms", online-queued, online)
	}
	return nil
}
