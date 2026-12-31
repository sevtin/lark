package utils

import (
	"google.golang.org/protobuf/proto"
	pb_msg "lark/pkg/proto/pb_msg"
)

func PrivateChatSessionKey(chatId int64, uid1 int64, uid2 int64) string {
	var (
		sessionKey string
	)
	if uid1 > uid2 {
		sessionKey = Int64ToString(chatId) + "-" + Int64ToString(uid1) + "-" + Int64ToString(uid2)
	} else {
		sessionKey = Int64ToString(chatId) + "-" + Int64ToString(uid2) + "-" + Int64ToString(uid1)
	}
	return MD5(sessionKey)
}

func GroupChatSessionKey(chatId int64, uid int64) string {
	var (
		sessionKey string
	)
	sessionKey = Int64ToString(chatId) + "-" + Int64ToString(uid)
	return MD5(sessionKey)
}

// MessageBodyString converts supported protobuf bodies to JSON, or returns text.
func MessageBodyString(messageType pb_msg.MsgType, data []byte) (string, error) {
	var message proto.Message
	switch messageType {
	case pb_msg.MsgType_MSG_TYPE_TEXT:
		message = new(pb_msg.TextMsg)
	case pb_msg.MsgType_MSG_TYPE_IMAGE:
		message = new(pb_msg.ImageMsg)
	case pb_msg.MsgType_MSG_TYPE_FILE:
		message = new(pb_msg.FileMsg)
	case pb_msg.MsgType_MSG_TYPE_VOICE:
		message = new(pb_msg.VoiceMsg)
	case pb_msg.MsgType_MSG_TYPE_VIDEO:
		message = new(pb_msg.VideoMsg)
	case pb_msg.MsgType_MSG_TYPE_MENTION_TEXT:
		message = new(pb_msg.AtMsg)
	case pb_msg.MsgType_MSG_TYPE_MERGE_FORWARD:
		message = new(pb_msg.MergeMsg)
	case pb_msg.MsgType_MSG_TYPE_CARD:
		message = new(pb_msg.CardMsg)
	case pb_msg.MsgType_MSG_TYPE_LOCATION:
		message = new(pb_msg.LocationMsg)
	case pb_msg.MsgType_MSG_TYPE_LINK:
		message = new(pb_msg.LinkMsg)
	case pb_msg.MsgType_MSG_TYPE_OPERATION_TIP:
		message = new(pb_msg.OperationTipMsg)
	default:
		return string(data), nil
	}
	if err := proto.Unmarshal(data, message); err != nil {
		return "", err
	}
	return JSONEncodeString(message)
}
