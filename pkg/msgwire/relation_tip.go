package msgwire

import (
	"errors"
	"math"

	"github.com/bytedance/sonic"

	"lark/pkg/constant"
	mq "lark/pkg/proto/pb_mq"
	pb "lark/pkg/proto/pb_msg"
)

// maxRelationTipMembers 与群服务一个成员批次的最大规模一致。
const maxRelationTipMembers = 500

// decodeRelationTip 仅接受可信生产者构造的系统关系事件，不作为用户操作命令。
func decodeRelationTip(envelope *mq.MQMessage) (*mq.MsgCommand, error) {
	m := envelope.Msg
	if m.ConvId == 0 || m.SenderUid != 0 || m.MsgType != pb.MsgType_MSG_TYPE_OPERATION_TIP || envelope.MemberVer == 0 || m.VisibilityScope != 0 || len(envelope.TargetUids) > 0 || len(envelope.ExcludedUids) > 0 || m.ReceiverUid != 0 || m.RootSeq != 0 || m.ReplySeq != 0 || m.RefSeq != 0 {
		return nil, errors.New("invalid relation tip envelope")
	}
	id := m.GetCliMsgId()
	if !requestUUID.MatchString(id) || envelope.MsgId != "0:send:"+id {
		return nil, errors.New("invalid relation tip identity")
	}
	tip := new(pb.OperationTipMsg)
	if err := sonic.Unmarshal(m.Body, tip); err != nil {
		return nil, err
	}
	data := tip.RelationTip
	if data.GetActor().GetUid() == 0 || data.Actor.Uid > math.MaxInt64 || tip.OperatorUid != data.Actor.Uid || tip.Code != 0 || tip.RefSeq != 0 || tip.Message != nil {
		return nil, errors.New("invalid relation tip actor or result")
	}
	switch tip.Operation {
	case pb.MsgOperation_MSG_OPERATION_FRIEND_ESTABLISHED:
		if m.ConvType != constant.ConversationTypePrivate || len(data.Members) != 1 {
			return nil, errors.New("invalid friendship tip")
		}
	case pb.MsgOperation_MSG_OPERATION_GROUP_MEMBER_INVITED:
		if m.ConvType != constant.ConversationTypeGroup || len(data.Members) == 0 || len(data.Members) > maxRelationTipMembers {
			return nil, errors.New("invalid invitation tip")
		}
	case pb.MsgOperation_MSG_OPERATION_GROUP_MEMBER_JOINED:
		if m.ConvType != constant.ConversationTypeGroup || len(data.Members) != 0 {
			return nil, errors.New("invalid join tip")
		}
	default:
		return nil, errors.New("unknown system relation operation")
	}
	seen := map[uint64]bool{data.Actor.Uid: true}
	for _, member := range data.Members {
		if member.GetUid() == 0 || member.Uid > math.MaxInt64 || seen[member.Uid] {
			return nil, errors.New("invalid relation tip members")
		}
		seen[member.Uid] = true
	}
	return &mq.MsgCommand{
		SystemTip: true,
		MemberVer: envelope.MemberVer,
		ConvType:  m.ConvType,
		Operation: &mq.MsgCommand_Send{Send: &pb.SendReq{
			ConvId:   m.ConvId,
			ConvType: m.ConvType,
			CliMsgId: id,
			MsgType:  m.MsgType,
			Body:     string(m.Body),
			SentTs:   m.SentTs,
		}},
	}, nil
}
