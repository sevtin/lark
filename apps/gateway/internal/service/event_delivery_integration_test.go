package service

import (
	"testing"
	"time"

	"github.com/IBM/sarama"
	"github.com/bytedance/sonic"
	"github.com/gorilla/websocket"
	"google.golang.org/protobuf/proto"

	"lark/apps/gateway/internal/ws"
	"lark/pkg/constant"
	event "lark/pkg/proto/pb_event"
	mq "lark/pkg/proto/pb_mq"
)

func TestEventConsumerDeliversOnceToRecipientsOnlineDevices(t *testing.T) {
	server, peers := localDeliveryPeers(t)
	body, err := proto.Marshal(&event.ReadEvent{Uid: 10, ConvId: 1, ReadSeq: 7, StateVer: 8, MsgCount: -1})
	if err != nil {
		t.Fatal(err)
	}
	message := &mq.MQEvent{TargetUids: []uint64{10, 10, 20, 999}, Event: &event.Event{
		EventId: 99, EventType: event.EventType_EVENT_TYPE_READ, Body: body,
	}}
	data, err := proto.Marshal(message)
	if err != nil {
		t.Fatal(err)
	}
	consumer := NewEventConsumer(NewWebSocketEventDelivery(server))
	if err := consumer.Handle(t.Context(), constant.KafkaTopicEventRelay, &sarama.ConsumerMessage{Key: []byte("99"), Value: data}); err != nil {
		t.Fatal(err)
	}
	for i, peer := range peers {
		if err := peer.WriteMessage(websocket.TextMessage, ws.WS_MSG_BUF_PING); err != nil {
			t.Fatal(err)
		}
		if err := peer.SetReadDeadline(time.Now().Add(time.Second)); err != nil {
			t.Fatal(err)
		}
		if i < 3 {
			kind, payload, err := peer.ReadMessage()
			if err != nil || kind != websocket.TextMessage {
				t.Fatalf("peer %d: kind=%d error=%v", i, kind, err)
			}
			var got event.Event
			if err := sonic.Unmarshal(payload, &got); err != nil || !proto.Equal(&got, message.Event) {
				t.Fatalf("peer %d event: %s, error: %v", i, payload, err)
			}
		}
		_, payload, err := peer.ReadMessage()
		if err != nil || string(payload) != ws.METHOD_PONG {
			t.Fatalf("peer %d received a duplicate or unauthorized event: %s, error: %v", i, payload, err)
		}
	}
}
