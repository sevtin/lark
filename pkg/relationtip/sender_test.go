package relationtip

import (
	"context"
	"errors"
	"testing"

	"github.com/bytedance/sonic"
	"google.golang.org/protobuf/proto"

	"lark/domain/repo"
	dto "lark/pkg/proto/dto_user"
	mq "lark/pkg/proto/pb_mq"
	pb "lark/pkg/proto/pb_msg"
)

type tipProfiles struct {
	repo.UserProfileRepository
	fail bool
}

func (p tipProfiles) FindDisplay(_ context.Context, _ []int64) ([]*dto.UserDisplay, error) {
	if p.fail {
		return nil, errors.New("profile lookup failed")
	}
	return []*dto.UserDisplay{{Uid: 10, Nickname: "张三"}, {Uid: 20, Nickname: "李四"}}, nil
}

type tipPublisher struct {
	calls   int
	message *mq.MQMessage
}

func (p *tipPublisher) EnQueueTopic(topic string, m proto.Message, key string) (int32, int64, error) {
	p.calls++
	p.message = proto.Clone(m).(*mq.MQMessage)
	return 0, 0, errors.New("broker unavailable")
}
func TestSendAttemptsOnceAndIgnoresBrokerFailure(t *testing.T) {
	for _, failProfiles := range []bool{false, true} {
		publisher := new(tipPublisher)
		sender := NewSender(tipProfiles{fail: failProfiles}, publisher)
		sender.Send(t.Context(), 9, 1, 3, pb.MsgOperation_MSG_OPERATION_FRIEND_ESTABLISHED, 10, []uint64{20}, 1000)
		if publisher.calls != 1 {
			t.Fatalf("send calls: %d", publisher.calls)
		}
		var body pb.OperationTipMsg
		if err := sonic.Unmarshal(publisher.message.Msg.Body, &body); err != nil {
			t.Fatal(err)
		}
		if body.RelationTip.Actor.Uid != 10 || body.RelationTip.Members[0].Uid != 20 {
			t.Fatal("lost relation participants")
		}
		if !failProfiles && body.RelationTip.Actor.DisplayName != "张三" {
			t.Fatal("lost nickname snapshot")
		}
		if failProfiles && body.RelationTip.Actor.DisplayName != "" {
			t.Fatal("profile failure retained a stale name")
		}
	}
}
