package ws

import (
	"sync"

	"github.com/gorilla/websocket"
)

// outboundMessage 构造后不可变，多平台投递、心跳和终止通知可共享同一载荷指针。
type outboundMessage struct {
	payload         []byte
	prepareFrame    bool
	frameOnce       sync.Once
	preparedFrame   *websocket.PreparedMessage
	closeAfterWrite bool
}

var (
	pingMessage  = newSharedOutboundMessage(WS_MSG_BUF_PING)
	pongMessage  = newSharedOutboundMessage(WS_MSG_BUF_PONG)
	closeMessage = newCloseMessage()
)

func newOutboundMessage(payload []byte) *outboundMessage {
	return &outboundMessage{payload: payload}
}

func newSharedOutboundMessage(payload []byte) *outboundMessage {
	message := newOutboundMessage(payload)
	// 帧构建延后到写入协程执行，生产者协程仅接管载荷并将指针入队。
	message.prepareFrame = true
	return message
}

func newCloseMessage() *outboundMessage {
	message := newSharedOutboundMessage(WS_MSG_BUF_CLOSE)
	message.closeAfterWrite = true
	return message
}

// frame 在写入协程中仅准备一次共享帧；单平台投递复用 Gorilla 写缓冲区，不分配预构建帧。
func (m *outboundMessage) frame() *websocket.PreparedMessage {
	if !m.prepareFrame {
		return nil
	}
	m.frameOnce.Do(func() {
		m.preparedFrame, _ = websocket.NewPreparedMessage(websocket.TextMessage, m.payload)
	})
	return m.preparedFrame
}
