package service

import (
	"context"
	"errors"
	"reflect"
	"testing"
	"time"

	"github.com/IBM/sarama"
	"github.com/RoaringBitmap/roaring/v2/roaring64"
	"google.golang.org/protobuf/proto"
	"lark/pkg/constant"
	pb "lark/pkg/proto/pb_group"
	mq "lark/pkg/proto/pb_mq"
	msg "lark/pkg/proto/pb_msg"
)

func TestRestrictedRelayRequiresExplicitAudience(t *testing.T) {
	publisher := new(capturePublisher)
	relay := &Relay{producer: publisher}
	data, err := proto.Marshal(&mq.MQMessage{MsgId: "restricted", Msg: &msg.Message{
		ConvId: 42, ConvType: 2, VisibilityScope: 1,
	}})
	if err != nil {
		t.Fatal(err)
	}
	record := &sarama.ConsumerMessage{Key: []byte("42"), Value: data}
	if err := relay.Handle(t.Context(), constant.KafkaTopicMsgStore, record); err == nil || publisher.message != nil {
		t.Fatal("restricted message without an audience was accepted")
	}
}

func TestTargetedRelayOmitsMemberSnapshot(t *testing.T) {
	for _, test := range []struct {
		name     string
		convType uint32
		targets  []int64
		excluded []int64
		want     []int64
	}{
		{name: "direct defaults to both friends", convType: 1, want: []int64{10, 20}},
		{name: "direct excludes sender", convType: 1, excluded: []int64{10}, want: []int64{20}},
		{name: "personal event", targets: []int64{30, 0, -1}, want: []int64{30}},
		{name: "group whitelist", convType: 2, targets: []int64{10, 20, 30}, excluded: []int64{10}, want: []int64{20}},
		{name: "group excludes all targets", convType: 2, targets: []int64{10, 30}, excluded: []int64{10}},
	} {
		t.Run(test.name, func(t *testing.T) {
			publisher := new(capturePublisher)
			relay := &Relay{producer: publisher}
			if test.convType == 2 {
				members, err := NewMembers(&memberClient{list: func(context.Context, *pb.ListMembersReq) (*pb.ListMembersResp, error) {
					t.Error("cached group membership unexpectedly triggered RPC")
					return nil, errors.New("unexpected RPC")
				}})
				if err != nil {
					t.Fatal(err)
				}
				defer members.Close()
				members.cache.SetWithTTL(42, &memberSnapshot{bitmap: roaring64.BitmapOf(10, 20), version: 7}, 1000, time.Hour)
				members.cache.Wait()
				relay.members = members
			}
			envelope := &mq.MQMessage{MsgId: "event", Msg: &msg.Message{ConvId: 42, ConvType: test.convType, SenderUid: 10, ReceiverUid: 20}, TargetUids: test.targets, ExcludedUids: test.excluded, MemberVer: 6}
			data, err := proto.Marshal(envelope)
			if err != nil {
				t.Fatal(err)
			}
			if err := relay.Handle(context.Background(), constant.KafkaTopicMsgStore, &sarama.ConsumerMessage{Key: []byte("42"), Value: data}); err != nil {
				t.Fatal(err)
			}
			if len(test.want) == 0 {
				if publisher.message != nil {
					t.Fatal("empty target intersection was published as a public broadcast")
				}
				return
			}
			got := publisher.message
			if got == nil || len(got.MemberBitmap) != 0 || got.MemberVer != 0 {
				t.Fatalf("targeted message carried member snapshot: %v", got)
			}
			if !reflect.DeepEqual(got.Message.TargetUids, test.want) || got.Message.MemberVer != 6 {
				t.Fatalf("targets or input version changed incorrectly: %v", got.Message)
			}
		})
	}
}

func TestPublicRelayCarriesMemberSnapshot(t *testing.T) {
	members, err := NewMembers(nil)
	if err != nil {
		t.Fatal(err)
	}
	defer members.Close()
	members.cache.SetWithTTL(42, &memberSnapshot{bitmap: roaring64.BitmapOf(10, 20), version: 7}, 1000, time.Hour)
	members.cache.Wait()
	publisher := new(capturePublisher)
	relay := &Relay{members: members, producer: publisher}
	data, err := proto.Marshal(&mq.MQMessage{MsgId: "event", Msg: &msg.Message{ConvId: 42, ConvType: 2}, MemberVer: 6, ExcludedUids: []int64{10}})
	if err != nil {
		t.Fatal(err)
	}
	if err := relay.Handle(context.Background(), constant.KafkaTopicMsgStore, &sarama.ConsumerMessage{Key: []byte("42"), Value: data}); err != nil {
		t.Fatal(err)
	}
	got := publisher.message
	bitmap := roaring64.New()
	if got == nil || bitmap.UnmarshalBinary(got.MemberBitmap) != nil || got.MemberVer != 7 || !bitmap.Equals(roaring64.BitmapOf(20)) || len(got.Message.TargetUids) != 0 {
		t.Fatalf("invalid public member snapshot: %v", got)
	}
}

func TestGroupBroadcastRejectsMissingMemberVersion(t *testing.T) {
	envelope := &mq.MQMessage{MsgId: "event", Msg: &msg.Message{ConvId: 42, ConvType: 2}}
	data, err := proto.Marshal(envelope)
	if err != nil {
		t.Fatal(err)
	}
	record := &sarama.ConsumerMessage{Key: []byte("42"), Value: data}
	if err := NewRelay(nil, nil).Handle(t.Context(), constant.KafkaTopicMsgStore, record); err == nil {
		t.Fatal("group broadcast accepted a missing member version")
	}
}
