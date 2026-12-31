package ws

import (
	"github.com/bytedance/sonic"
	"lark/pkg/xhttp"
)

// KickNotification 表示会话被替换的应用层原因。
type KickNotification struct {
	Code    int32  `json:"code"`
	Message string `json:"msg"`
}

var kickMessage = newKickMessage()

func newKickMessage() *outboundMessage {
	payload, err := sonic.Marshal(Stream{Method: METHOD_KICK, Data: KickNotification{
		Code:    xhttp.ERROR_CODE_HTTP_ACCOUNT_KICKED_OUT,
		Message: xhttp.ERROR_HTTP_ACCOUNT_KICKED_OUT,
	}})
	if err != nil {
		panic(err)
	}
	message := newSharedOutboundMessage(payload)
	message.closeAfterWrite = true
	return message
}

func (c *Client) kick() {
	c.closeWithMessage(kickMessage)
}
