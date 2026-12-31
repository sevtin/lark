package ws

import (
	"errors"

	"github.com/bytedance/sonic"
)

const (
	// METHOD_PING 标识应用层心跳探测消息。
	METHOD_PING = "PING"
	// METHOD_PONG 标识应用层心跳应答消息。
	METHOD_PONG = "PONG"
	// METHOD_CLOSE 标识应用层关闭连接消息。
	METHOD_CLOSE = "CLOSE"
	// METHOD_KICK 标识应用层踢下线消息。
	METHOD_KICK = "KICK"
)

type Stream struct {
	Method string `json:"method"`
	Data   any    `json:"data"`
}

// streamJSON 保留通用 JSON 数据，以 json.Number 表示数字，避免大整数精度丢失。
var streamJSON = sonic.Config{
	EscapeHTML:  true,
	SortMapKeys: true,
	UseNumber:   true,
}.Froze()

// decode 在解码或分发前校验整帧，拒绝尾随内容。
func (s *Stream) decode(payload []byte) error {
	if !sonic.Valid(payload) {
		return errors.New("websocket message must contain exactly one valid JSON value")
	}
	return streamJSON.Unmarshal(payload, s)
}
