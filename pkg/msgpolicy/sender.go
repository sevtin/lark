package msgpolicy

import (
	"strings"

	"google.golang.org/protobuf/proto"

	"lark/pkg/constant"
	dto "lark/pkg/proto/dto_msg"
	pb "lark/pkg/proto/pb_msg"
)

// ForViewer 私聊发送者名称可能是接收人设置的备注，不向本人回显，也不修改共享缓存。
func ForViewer(m *pb.Message, uid uint64) *pb.Message {
	if m == nil || m.ConvType != constant.ConversationTypePrivate || m.SenderName == "" || m.ReceiverUid == uid {
		return m
	}
	view := proto.Clone(m).(*pb.Message)
	view.SenderName = ""
	return view
}

// SenderName统一新消息的发送人快照：群昵称优先，私聊取接收方备注，空值用公开昵称。
func SenderName(access *dto.Access, publicName string) string {
	name := access.Alias
	if access.ConvType == constant.ConversationTypePrivate {
		name = access.ReceiverRemark
	}
	if strings.TrimSpace(name) == "" {
		return publicName
	}
	return name
}
