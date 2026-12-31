// Package msgwire maps typed operations to the shared Kafka envelope.
package msgwire

import (
	"errors"
	"fmt"
	"math"
	"regexp"
	"strconv"

	"github.com/bytedance/sonic"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protoreflect"

	"lark/pkg/msgpolicy"
	mq "lark/pkg/proto/pb_mq"
	pb "lark/pkg/proto/pb_msg"
)

func Command(command *mq.MsgCommand) (*mq.MQMessage, error) {
	req, operation, uuid := msgpolicy.RequestOf(command)
	if req == nil {
		return nil, errors.New("missing MQ operation")
	}
	m := &pb.Message{
		ConvId:       req.GetConvId(),
		SenderUid:    uint64(req.GetUid()),
		Source:       pb.MsgSource_MSG_SOURCE_USER,
		ReceiverUid:  command.ReceiverUid,
		ConvType:     command.ConvType,
		SenderName:   command.SenderName,
		SenderAvatar: command.SenderAvatar,
	}
	envelope := &mq.MQMessage{ExpectedServerEpoch: req.GetExpectedServerEpoch(), MsgId: strconv.FormatInt(req.GetUid(), 10) + ":" + operation + ":" + uuid, Msg: m, MemberVer: command.MemberVer}
	tip := &pb.OperationTipMsg{Operation: OperationType(operation), RequestUuid: uuid, OperatorUid: uint64(req.GetUid())}
	switch v := command.Operation.(type) {
	case *mq.MsgCommand_Send:
		r := v.Send
		m.CliMsgId = &r.CliMsgId
		m.MsgType = r.MsgType
		m.Body = []byte(r.Body)
		m.RootSeq = r.RootSeq
		m.ReplySeq = r.ReplySeq
		m.SentTs = r.SentTs
		if len(r.VisibleUids) > 0 {
			m.VisibilityScope = msgpolicy.VisibilitySelectedMembers
			for _, uid := range r.VisibleUids {
				if uid > math.MaxInt64 {
					return nil, errors.New("target UID exceeds identity range")
				}
				envelope.TargetUids = append(envelope.TargetUids, int64(uid))
			}
		}
		return envelope, nil
	case *mq.MsgCommand_MarkRead:
		tip.ReadSeq = v.MarkRead.ReadSeq
	case *mq.MsgCommand_Recall:
		tip.RefSeq = v.Recall.MsgSeq
	case *mq.MsgCommand_Update:
		tip.RefSeq = v.Update.MsgSeq
		tip.Body = v.Update.Body
		tip.ExpectedChangeSeq = v.Update.ExpectedChangeSeq
	case *mq.MsgCommand_Delete:
		tip.RefSeq = v.Delete.MsgSeq
	case *mq.MsgCommand_Pin:
		tip.RefSeq = v.Pin.MsgSeq
	case *mq.MsgCommand_Unpin:
		tip.RefSeq = v.Unpin.MsgSeq
	case *mq.MsgCommand_Forward:
		tip.Items = v.Forward.Items
		tip.Title = v.Forward.Title
		body, err := sonic.MarshalString(&pb.MergeMsg{Title: v.Forward.Title, Items: command.ForwardMessages})
		if err != nil {
			return nil, err
		}
		tip.Body = body
	}
	m.MsgType = pb.MsgType_MSG_TYPE_OPERATION_TIP
	body, err := sonic.Marshal(tip)
	if err != nil {
		return nil, err
	}
	m.Body = body
	return envelope, nil
}
func DecodeCommand(envelope *mq.MQMessage) (*mq.MsgCommand, error) {
	m := envelope.GetMsg()
	if m != nil && m.Source == pb.MsgSource_MSG_SOURCE_SYSTEM {
		return decodeRelationTip(envelope)
	}
	if m == nil || m.ConvId == 0 || m.SenderUid == 0 || m.SenderUid > math.MaxInt64 {
		return nil, errors.New("invalid command message identity")
	}
	if len(envelope.ExcludedUids) > 0 {
		return nil, errors.New("command exclusions are not supported")
	}
	uid := int64(m.SenderUid)
	command := &mq.MsgCommand{
		MemberVer:    envelope.MemberVer,
		ReceiverUid:  m.ReceiverUid,
		ConvType:     m.ConvType,
		SenderName:   m.SenderName,
		SenderAvatar: m.SenderAvatar,
	}
	if m.MsgType != pb.MsgType_MSG_TYPE_OPERATION_TIP {
		req := &pb.SendReq{
			Uid:      uid,
			ConvId:   m.ConvId,
			ConvType: m.ConvType,
			CliMsgId: m.GetCliMsgId(),
			MsgType:  m.MsgType,
			Body:     string(m.Body),
			RootSeq:  m.RootSeq,
			ReplySeq: m.ReplySeq,
			SentTs:   m.SentTs,
		}
		if m.VisibilityScope != msgpolicy.VisibilityAllMembers && m.VisibilityScope != msgpolicy.VisibilitySelectedMembers {
			return nil, errors.New("unknown command visibility")
		}
		if (len(envelope.TargetUids) > 0) != (m.VisibilityScope == msgpolicy.VisibilitySelectedMembers) {
			return nil, errors.New("command visibility does not match explicit targets")
		}
		for _, target := range envelope.TargetUids {
			if target <= 0 {
				return nil, errors.New("invalid target UID")
			}
			req.VisibleUids = append(req.VisibleUids, uint64(target))
		}
		command.Operation = &mq.MsgCommand_Send{Send: req}
	} else {
		if len(envelope.TargetUids) > 0 || m.VisibilityScope != msgpolicy.VisibilityAllMembers {
			return nil, errors.New("operation command cannot override its access scope")
		}
		tip := new(pb.OperationTipMsg)
		if err := sonic.Unmarshal(m.Body, tip); err != nil {
			return nil, fmt.Errorf("decode operation body: %w", err)
		}
		if tip.OperatorUid != m.SenderUid {
			return nil, errors.New("operation actor mismatch")
		}
		switch tip.Operation {
		case pb.MsgOperation_MSG_OPERATION_MARK_READ:
			command.Operation = &mq.MsgCommand_MarkRead{MarkRead: &pb.MarkReadReq{Uid: uid, ConvId: m.ConvId, ConvType: m.ConvType, ReadSeq: tip.ReadSeq, RequestUuid: tip.RequestUuid}}
		case pb.MsgOperation_MSG_OPERATION_RECALL:
			command.Operation = &mq.MsgCommand_Recall{Recall: &pb.RecallReq{Uid: uid, ConvId: m.ConvId, ConvType: m.ConvType, MsgSeq: tip.RefSeq, RequestUuid: tip.RequestUuid}}
		case pb.MsgOperation_MSG_OPERATION_UPDATE:
			command.Operation = &mq.MsgCommand_Update{Update: &pb.UpdateReq{Uid: uid, ConvId: m.ConvId, ConvType: m.ConvType, MsgSeq: tip.RefSeq, RequestUuid: tip.RequestUuid, Body: tip.Body, ExpectedChangeSeq: tip.ExpectedChangeSeq}}
		case pb.MsgOperation_MSG_OPERATION_DELETE:
			command.Operation = &mq.MsgCommand_Delete{Delete: &pb.DeleteReq{Uid: uid, ConvId: m.ConvId, ConvType: m.ConvType, MsgSeq: tip.RefSeq, RequestUuid: tip.RequestUuid}}
		case pb.MsgOperation_MSG_OPERATION_PIN:
			command.Operation = &mq.MsgCommand_Pin{Pin: &pb.PinReq{Uid: uid, ConvId: m.ConvId, ConvType: m.ConvType, MsgSeq: tip.RefSeq, RequestUuid: tip.RequestUuid}}
		case pb.MsgOperation_MSG_OPERATION_UNPIN:
			command.Operation = &mq.MsgCommand_Unpin{Unpin: &pb.UnpinReq{Uid: uid, ConvId: m.ConvId, ConvType: m.ConvType, MsgSeq: tip.RefSeq, RequestUuid: tip.RequestUuid}}
		case pb.MsgOperation_MSG_OPERATION_FORWARD:
			command.Operation = &mq.MsgCommand_Forward{Forward: &pb.ForwardReq{Uid: uid, ConvId: m.ConvId, ConvType: m.ConvType, CliMsgId: tip.RequestUuid, Items: tip.Items, Title: tip.Title}}
			merged := new(pb.MergeMsg)
			if err := sonic.UnmarshalString(tip.Body, merged); err != nil {
				return nil, fmt.Errorf("decode forward snapshots: %w", err)
			}
			command.ForwardMessages = merged.Items
		default:
			return nil, errors.New("unknown operation command")
		}
	}
	req, operation, uuid := msgpolicy.RequestOf(command)
	field := req.ProtoReflect().Descriptor().Fields().ByName("expected_server_epoch")
	req.ProtoReflect().Set(field, protoreflect.ValueOfString(envelope.ExpectedServerEpoch))
	if !requestUUID.MatchString(uuid) {
		return nil, errors.New("invalid command request UUID")
	}
	if envelope.MsgId != strconv.FormatInt(uid, 10)+":"+operation+":"+uuid {
		return nil, errors.New("command id does not match request identity")
	}
	if req == nil {
		return nil, errors.New("empty MQ command")
	}
	return command, nil
}
func Notification(notice *mq.MsgNotification, message *pb.Message) (*mq.MQMessage, error) {
	if notice.Operation < pb.MsgOperation_MSG_OPERATION_MARK_READ || notice.Operation > pb.MsgOperation_MSG_OPERATION_SEND {
		return nil, errors.New("invalid message notification operation")
	}

	envelope := &mq.MQMessage{MsgId: strconv.FormatUint(notice.EventId, 10), MemberVer: notice.MemberVer, ExcludedUids: append([]int64(nil), notice.ExcludedUids...)}
	if notice.Uid > 0 {
		envelope.TargetUids = []int64{notice.Uid}
	} else if notice.VisibilityScope == msgpolicy.VisibilitySelectedMembers {
		for _, uid := range notice.VisibleUids {
			if uid > math.MaxInt64 {
				return nil, errors.New("visible UID exceeds identity range")
			}
			envelope.TargetUids = append(envelope.TargetUids, int64(uid))
		}
		if len(envelope.TargetUids) == 0 {
			return nil, errors.New("restricted notification has no recipients")
		}
	} else if notice.VisibilityScope != msgpolicy.VisibilityAllMembers {
		return nil, errors.New("unknown notification visibility")
	}
	if notice.Code == 0 && (notice.Operation == pb.MsgOperation_MSG_OPERATION_SEND || notice.Operation == pb.MsgOperation_MSG_OPERATION_FORWARD) {
		if message == nil {
			return nil, errors.New("successful send notification is missing its committed message")
		}
		envelope.Msg = proto.Clone(message).(*pb.Message)
		return envelope, nil
	}
	tip := &pb.OperationTipMsg{
		Operation:   notice.Operation,
		RefSeq:      notice.MsgSeq,
		OperatorUid: uint64(notice.ActorUid),
		RequestUuid: notice.RequestUuid,
		Code:        notice.Code,
		Msg:         notice.Msg,
		EventSeq:    notice.EventSeq,
		Message:     message,
	}
	if notice.RefSeq > 0 {
		tip.RefSeq = notice.RefSeq
	}
	if notice.Operation == pb.MsgOperation_MSG_OPERATION_MARK_READ {
		tip.ReadSeq = notice.MsgSeq
	}
	body, err := sonic.Marshal(tip)
	if err != nil {
		return nil, err
	}
	envelope.Msg = &pb.Message{
		ConvId:          notice.ConvId,
		MsgSeq:          notice.MsgSeq,
		SrvMsgId:        notice.SrvMsgId,
		Source:          pb.MsgSource_MSG_SOURCE_SYSTEM,
		MsgType:         pb.MsgType_MSG_TYPE_OPERATION_TIP,
		Body:            body,
		RefSeq:          tip.RefSeq,
		ChangeSeq:       notice.EventSeq,
		VisibilityScope: notice.VisibilityScope,
	}
	if message != nil {
		envelope.Msg.ConvType = message.ConvType
		envelope.Msg.SenderUid = message.SenderUid
		envelope.Msg.ReceiverUid = message.ReceiverUid
	}
	return envelope, nil
}

// OperationType 将幂等记录使用的操作名转换为消息协议枚举；未知名称返回未指定。
func OperationType(name string) pb.MsgOperation {
	switch name {
	case "mark_read":
		return pb.MsgOperation_MSG_OPERATION_MARK_READ
	case "recall":
		return pb.MsgOperation_MSG_OPERATION_RECALL
	case "update":
		return pb.MsgOperation_MSG_OPERATION_UPDATE
	case "delete":
		return pb.MsgOperation_MSG_OPERATION_DELETE
	case "pin":
		return pb.MsgOperation_MSG_OPERATION_PIN
	case "unpin":
		return pb.MsgOperation_MSG_OPERATION_UNPIN
	case "forward":
		return pb.MsgOperation_MSG_OPERATION_FORWARD
	case "send":
		return pb.MsgOperation_MSG_OPERATION_SEND
	}
	return pb.MsgOperation_MSG_OPERATION_UNSPECIFIED
}

var requestUUID = regexp.MustCompile(`^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$`)
