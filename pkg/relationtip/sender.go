// Package relationtip 在关系事务提交后发送结构化系统提示。
package relationtip

import (
	"context"
	"strconv"

	"github.com/bytedance/sonic"
	"google.golang.org/protobuf/proto"

	"lark/domain/repo"
	"lark/pkg/constant"
	"lark/pkg/msgwire"
	mq "lark/pkg/proto/pb_mq"
	pb "lark/pkg/proto/pb_msg"
	"lark/pkg/utils"
)

type Publisher interface {
	EnQueueTopic(topic string, message proto.Message, key string) (int32, int64, error)
}

type Notifier interface {
	Send(ctx context.Context, convID uint64, convType uint32, memberVer uint64, operation pb.MsgOperation, actor uint64, members []uint64, now uint64)
}

type Sender struct {
	profiles repo.UserProfileRepository
	producer Publisher
	newUUID  func() string
}

func NewSender(profiles repo.UserProfileRepository, producer Publisher) *Sender {
	return &Sender{profiles: profiles, producer: producer, newUUID: utils.NewUUID}
}

// Send 只尝试发送一次，发送结果不影响已提交的关系，不持久化待办或补偿。
func (s *Sender) Send(ctx context.Context, convID uint64, convType uint32, memberVer uint64, operation pb.MsgOperation, actor uint64, members []uint64, now uint64) {
	ids := make([]int64, 0, len(members)+1)
	ids = append(ids, int64(actor))
	for _, uid := range members {
		ids = append(ids, int64(uid))
	}
	names := make(map[uint64]string, len(ids))
	profiles, err := s.profiles.FindDisplay(ctx, ids)
	if err == nil {
		for _, profile := range profiles {
			names[uint64(profile.Uid)] = profile.Nickname
		}
	}
	data := &pb.RelationTip{Actor: &pb.OperationUser{Uid: actor, DisplayName: names[actor]}}
	for _, uid := range members {
		data.Members = append(data.Members, &pb.OperationUser{Uid: uid, DisplayName: names[uid]})
	}
	body, err := sonic.Marshal(&pb.OperationTipMsg{Operation: operation, OperatorUid: actor, RelationTip: data})
	if err != nil {
		return
	}
	id := s.newUUID()
	envelope := &mq.MQMessage{
		MsgId:     "0:send:" + id,
		MemberVer: memberVer,
		Msg: &pb.Message{
			ConvId:   convID,
			ConvType: convType,
			Source:   pb.MsgSource_MSG_SOURCE_SYSTEM,
			MsgType:  pb.MsgType_MSG_TYPE_OPERATION_TIP,
			Body:     body,
			SentTs:   now,
			CliMsgId: &id,
		},
	}
	if _, err := msgwire.DecodeCommand(envelope); err != nil {
		return
	}
	_, _, _ = s.producer.EnQueueTopic(constant.KafkaTopicMsg, envelope, strconv.FormatUint(convID, 10))
}
