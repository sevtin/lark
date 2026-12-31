package msgpolicy

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"time"
	"unicode/utf16"

	"github.com/bytedance/sonic"
	"google.golang.org/protobuf/proto"

	"lark/pkg/constant"
	dto "lark/pkg/proto/dto_msg"
	mq "lark/pkg/proto/pb_mq"
	pb "lark/pkg/proto/pb_msg"
)

// CanSend evaluates the current conversation snapshot; it is not a distributed lock.
func CanSend(a *dto.Access, typ pb.MsgType) bool {
	return canSendAt(a, typ, uint64(time.Now().UnixMilli()))
}

// IsFunding识别只能由已提交资金事实产生的六类正文。
func IsFunding(typ pb.MsgType) bool {
	return typ >= pb.MsgType_MSG_TYPE_RED_ENVELOPE && typ <= pb.MsgType_MSG_TYPE_TRANSFER_REFUND
}

// CanForward 只判断消息本身是否允许作为转发源，调用方仍须实时验证成员与可见性。
// 合并卡片及带来源标记的逐条转发消息均禁止再次转发。
func CanForward(message *pb.Message) bool {
	return message != nil && message.Status == pb.MsgStatus_MSG_STATUS_NORMAL &&
		message.MsgType >= pb.MsgType_MSG_TYPE_TEXT && message.MsgType <= pb.MsgType_MSG_TYPE_LINK &&
		message.MsgType != pb.MsgType_MSG_TYPE_MERGE_FORWARD && message.ForwardParentId == 0
}

// SendDeniedMessage 返回发送权限拒绝的用户提示，不能据此判断会话历史访问权限。
func SendDeniedMessage(a *dto.Access) string {
	if a != nil && a.ConvType == constant.ConversationTypePrivate && a.PrivateBlocked {
		return "你已将对方加入黑名单，无法发送消息"
	}
	if a != nil && a.ConvType == constant.ConversationTypePrivate && a.PrivateBlockedBy {
		return "对方拒绝接收你的消息"
	}
	if a != nil && a.ConvType == constant.ConversationTypePrivate && a.PrivateSendBlocked {
		return "你与对方已不是好友，请重新添加好友后再发送"
	}
	return "当前会话不允许发送该消息"
}

func canSendAt(a *dto.Access, typ pb.MsgType, nowMillis uint64) bool {
	if a == nil || a.ConvStatus != 0 {
		return false
	}
	if a.ConvType == constant.ConversationTypePrivate && (a.PrivateSendBlocked || a.PrivateBlocked || a.PrivateBlockedBy) {
		return false
	}
	if a.ConvType == 3 && a.Role == constant.ConversationRoleMember {
		return false
	}
	if a.Role == constant.ConversationRoleOwner {
		return true
	}
	rights := a.Permissions
	if a.Role == constant.ConversationRoleAdmin {
		// 管理员豁免全员禁言，但不能绕过群主设置的个人禁言。
		rights = 0
	}
	if a.BannedUntilTs == 0 || a.BannedUntilTs > nowMillis {
		rights |= a.BannedRights
	}
	bit := constant.ConversationRestrictMedia
	if typ == pb.MsgType_MSG_TYPE_TEXT || typ == pb.MsgType_MSG_TYPE_MENTION_TEXT || typ == pb.MsgType_MSG_TYPE_LINK {
		bit = constant.ConversationRestrictText
	}
	return rights&bit == 0
}
func CanPin(a *dto.Access) bool {
	return canPinAt(a, uint64(time.Now().UnixMilli()))
}

func canPinAt(a *dto.Access, nowMillis uint64) bool {
	if a == nil || a.ConvStatus != 0 {
		return false
	}
	if a.ConvType == 1 || a.Role == constant.ConversationRoleOwner {
		return true
	}
	if a.Role == constant.ConversationRoleAdmin {
		return a.AdminRights&constant.ConversationAdminPin != 0
	}
	rights := a.Permissions
	if a.BannedUntilTs == 0 || a.BannedUntilTs > nowMillis {
		rights |= a.BannedRights
	}
	return rights&constant.ConversationRestrictPin == 0
}
func InHistory(a *dto.Access, seq uint64) bool {
	return a != nil && seq > AccessHistoryLower(a)
}

// Body validates structured content and returns explicit mention targets.
func Body(typ pb.MsgType, body string) ([]uint64, bool, error) {
	var dst any
	switch typ {
	case pb.MsgType_MSG_TYPE_TEXT:
		dst = new(pb.TextMsg)
	case pb.MsgType_MSG_TYPE_IMAGE:
		dst = new(pb.ImageMsg)
	case pb.MsgType_MSG_TYPE_VOICE:
		dst = new(pb.VoiceMsg)
	case pb.MsgType_MSG_TYPE_VIDEO:
		dst = new(pb.VideoMsg)
	case pb.MsgType_MSG_TYPE_FILE:
		dst = new(pb.FileMsg)
	case pb.MsgType_MSG_TYPE_MENTION_TEXT:
		dst = new(pb.AtMsg)
	case pb.MsgType_MSG_TYPE_CARD:
		dst = new(pb.CardMsg)
	case pb.MsgType_MSG_TYPE_LOCATION:
		dst = new(pb.LocationMsg)
	case pb.MsgType_MSG_TYPE_LINK:
		dst = new(pb.LinkMsg)
	default:
		return nil, false, errors.New("该消息类型不能直接发送")
	}
	if err := sonic.UnmarshalString(body, dst); err != nil {
		return nil, false, errors.New("消息正文不是有效的类型JSON")
	}
	resource := func(r *pb.ResourceRef) bool { return r != nil && r.ResourceId != "" && r.SizeBytes >= 0 }
	image := func(r *pb.ImageAsset) bool { return r != nil && resource(r.Object) && r.Width > 0 && r.Height > 0 }
	valid := true
	switch v := dst.(type) {
	case *pb.TextMsg:
		valid = v.Content != ""
	case *pb.ImageMsg:
		valid = image(v.Source) && (v.Thumbnail == nil || image(v.Thumbnail))
	case *pb.VoiceMsg:
		valid = resource(v.Source) && v.DurationMs > 0
		for _, x := range v.Waveform {
			valid = valid && x <= 100
		}
	case *pb.VideoMsg:
		valid = resource(v.Source) && v.DurationMs > 0 && v.Width > 0 && v.Height > 0 && (v.Cover == nil || image(v.Cover))
	case *pb.FileMsg:
		valid = resource(v.Source) && v.FileName != "" && (v.Thumbnail == nil || image(v.Thumbnail))
	case *pb.CardMsg:
		valid = v.CardType >= pb.CardType_CARD_TYPE_USER && v.CardType <= pb.CardType_CARD_TYPE_CHANNEL && v.TargetId != ""
	case *pb.LocationMsg:
		valid = v.Longitude >= -180 && v.Longitude <= 180 && v.Latitude >= -90 && v.Latitude <= 90
	case *pb.LinkMsg:
		valid = len(v.Url) > 0 && (len(v.Url) >= 7 && v.Url[:7] == "http://" || len(v.Url) >= 8 && v.Url[:8] == "https://")
	case *pb.AtMsg:
		if v.Content == "" || len(v.Mentions) > 500 {
			return nil, false, errors.New("@正文或数量不合法")
		}
		units := utf16.Encode([]rune(v.Content))
		used := make([]bool, len(units))
		seen := map[uint64]bool{}
		var uids []uint64
		all := false
		for _, m := range v.Mentions {
			if m == nil || m.Length == 0 {
				return nil, false, errors.New("@文本范围不合法")
			}
			end := uint64(m.Offset) + uint64(m.Length)
			if end > uint64(len(units)) {
				return nil, false, errors.New("@文本范围越界")
			}
			if m.Offset > 0 && units[m.Offset] >= 0xDC00 && units[m.Offset] <= 0xDFFF {
				return nil, false, errors.New("@起点拆分UTF-16字符")
			}
			if end < uint64(len(units)) && units[end] >= 0xDC00 && units[end] <= 0xDFFF {
				return nil, false, errors.New("@终点拆分UTF-16字符")
			}
			for i := uint64(m.Offset); i < end; i++ {
				if used[i] {
					return nil, false, errors.New("@文本范围重叠")
				}
				used[i] = true
			}
			if m.Uid == 0 {
				all = true
			} else if !seen[m.Uid] {
				uids = append(uids, m.Uid)
				seen[m.Uid] = true
			}
		}
		return uids, all, nil
	}
	if !valid {
		return nil, false, fmt.Errorf("%s正文内容不合法", typ)
	}
	return nil, false, nil
}

type Request interface {
	proto.Message
	GetUid() int64
	GetConvId() uint64
	GetExpectedServerEpoch() string
}

func RequestOf(c *mq.MsgCommand) (Request, string, string) {
	switch v := c.Operation.(type) {
	case *mq.MsgCommand_Send:
		return v.Send, "send", v.Send.CliMsgId
	case *mq.MsgCommand_MarkRead:
		return v.MarkRead, "mark_read", v.MarkRead.RequestUuid
	case *mq.MsgCommand_Recall:
		return v.Recall, "recall", v.Recall.RequestUuid
	case *mq.MsgCommand_Update:
		return v.Update, "update", v.Update.RequestUuid
	case *mq.MsgCommand_Delete:
		return v.Delete, "delete", v.Delete.RequestUuid
	case *mq.MsgCommand_Pin:
		return v.Pin, "pin", v.Pin.RequestUuid
	case *mq.MsgCommand_Unpin:
		return v.Unpin, "unpin", v.Unpin.RequestUuid
	case *mq.MsgCommand_Forward:
		return v.Forward, "forward", v.Forward.CliMsgId
	}
	return nil, "", ""
}

// RequestHash excludes the login session: retries across sessions keep business identity.
func RequestHash(req Request) (string, error) {
	copy := proto.Clone(req)
	field := copy.ProtoReflect().Descriptor().Fields().ByName("session_id")
	if field != nil {
		copy.ProtoReflect().Clear(field)
	}
	raw, err := proto.MarshalOptions{Deterministic: true}.Marshal(copy)
	if err != nil {
		return "", err
	}
	digest := sha256.Sum256(raw)
	return hex.EncodeToString(digest[:]), nil
}
