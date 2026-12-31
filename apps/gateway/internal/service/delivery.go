package service

import (
	"context"
	"fmt"
	"math"

	"github.com/RoaringBitmap/roaring/v2/roaring64"
	"github.com/bytedance/sonic"

	"lark/apps/gateway/internal/ws"
	mq "lark/pkg/proto/pb_mq"
)

type messageSender interface {
	SendToUsers(ctx context.Context, userIDs []int64, message []byte) (onlinePlatforms int, queuedPlatforms int, err error)
	SendToMatching(ctx context.Context, matches func(userID int64) bool, message []byte) (onlinePlatforms int, queuedPlatforms int, err error)
}

// WebSocketDelivery 将一条 MQ 消息编码一次，向本机符合接收范围的用户投递。
type WebSocketDelivery struct{ sender messageSender }

func NewWebSocketDelivery(server *ws.Server) *WebSocketDelivery {
	return &WebSocketDelivery{sender: server}
}

func (d *WebSocketDelivery) Deliver(ctx context.Context, message *mq.MQMessage, members *roaring64.Bitmap) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if message == nil || message.Msg == nil || members == nil {
		return fmt.Errorf("invalid websocket delivery message or recipients")
	}
	if members.IsEmpty() {
		return nil
	}
	payload, err := sonic.Marshal(message.Msg)
	if err != nil {
		return fmt.Errorf("encode websocket message: %w", err)
	}
	var online, queued int
	if len(message.TargetUids) > 0 {
		// 仅展开已过滤的目标名单；公开群消息不展开群成员数组。
		targets := make([]int64, 0, len(message.TargetUids))
		iterator := members.Iterator()
		for iterator.HasNext() {
			uid := iterator.Next()
			if uid > 0 && uid <= math.MaxInt64 {
				targets = append(targets, int64(uid))
			}
		}
		online, queued, err = d.sender.SendToUsers(ctx, targets, payload)
	} else {
		online, queued, err = d.sender.SendToMatching(ctx, func(uid int64) bool {
			return uid > 0 && members.Contains(uint64(uid))
		}, payload)
	}
	if err != nil {
		return fmt.Errorf("send websocket message: %w", err)
	}
	if queued < online {
		return fmt.Errorf("websocket delivery queues rejected %d of %d online platforms", online-queued, online)
	}
	return nil
}
