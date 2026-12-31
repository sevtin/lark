package ws

import "context"

// SendMessage 仅返回客户端是否在线，不表示消息已入队或送达。
// 异步发送流程接管 message，调用方此后不得修改或复用其底层数组。
func (h *Hub) SendMessage(userID int64, platform int32, message []byte) int32 {
	client, ok := h.sessions.load(newClientKey(userID, platform))
	if !ok || !client.Send(message) {
		return WS_CLIENT_OFFLINE
	}
	return WS_SEND_MSG_SUCCESS
}

// SendToUser 向本机指定用户的平台 1～5 发送消息，跳过离线或正在关闭的连接。
// 返回本次逐个平台查询时的在线数及实际入队数，不代表送达或已读；各平台独立接纳消息。
// 各连接共享同一不可变载荷和预构建帧，调用后不得修改或复用 message 的底层数组。
func (h *Hub) SendToUser(userID int64, message []byte) (onlinePlatforms int, queuedPlatforms int) {
	onlinePlatforms, queuedPlatforms, _ = h.SendToUsers(context.Background(), []int64{userID}, message)
	return onlinePlatforms, queuedPlatforms
}

// SendToUsers 按用户和平台直接查询连接，适合小范围定向消息；重复 UID 只投递一次。
// 一次调用共享同一载荷和帧，返回在线平台数、实际入队数及取消错误。
func (h *Hub) SendToUsers(ctx context.Context, userIDs []int64, message []byte) (onlinePlatforms int, queuedPlatforms int, err error) {
	var shared *outboundMessage
	var seen map[int64]struct{}
	if len(userIDs) > 1 {
		seen = make(map[int64]struct{}, len(userIDs))
	}
	for _, uid := range userIDs {
		if err := ctx.Err(); err != nil {
			return onlinePlatforms, queuedPlatforms, err
		}
		if uid <= 0 {
			continue
		}
		if seen != nil {
			if _, exists := seen[uid]; exists {
				continue
			}
			seen[uid] = struct{}{}
		}
		for platform := int32(1); platform <= 5; platform++ {
			client, ok := h.sessions.load(newClientKey(uid, platform))
			if !ok || !client.isOnline() {
				continue
			}
			onlinePlatforms++
			if len(message) == 0 {
				continue
			}
			if shared == nil {
				shared = newSharedOutboundMessage(message)
			}
			if client.sendShared(shared) {
				queuedPlatforms++
			}
		}
	}
	return onlinePlatforms, queuedPlatforms, ctx.Err()
}

// SendToMatching 向本机匹配用户的平台 1～5 投递，不展开外部成员集合。
// matches 在注册表锁外执行；message 的所有权与 SendToUser 相同。
func (h *Hub) SendToMatching(ctx context.Context, matches func(userID int64) bool, message []byte) (onlinePlatforms int, queuedPlatforms int, err error) {
	if err = ctx.Err(); err != nil {
		return 0, 0, err
	}
	var shared *outboundMessage
	h.sessions.forEach(func(client *Client) {
		if err != nil {
			return
		}
		if err = ctx.Err(); err != nil {
			return
		}
		if client.key.UserID <= 0 || client.key.Platform < 1 || client.key.Platform > 5 || !client.isOnline() || !matches(client.key.UserID) {
			return
		}
		onlinePlatforms++
		if len(message) == 0 {
			return
		}
		if shared == nil {
			shared = newSharedOutboundMessage(message)
		}
		if client.sendShared(shared) {
			queuedPlatforms++
		}
	})
	if err == nil {
		err = ctx.Err()
	}
	return onlinePlatforms, queuedPlatforms, err
}
