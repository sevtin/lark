package service

import (
	"context"
	"net"
	"testing"
	"time"

	"github.com/IBM/sarama"
	"github.com/RoaringBitmap/roaring/v2/roaring64"
	"github.com/bytedance/sonic"
	"github.com/gorilla/websocket"
	"google.golang.org/protobuf/proto"

	"lark/apps/gateway/internal/ws"
	"lark/pkg/conf"
	"lark/pkg/constant"
	mq "lark/pkg/proto/pb_mq"
	pb "lark/pkg/proto/pb_msg"
)

func localDeliveryPeers(t *testing.T) (*ws.Server, []*websocket.Conn) {
	t.Helper()
	ready := make(chan *ws.Message, 4)
	server := ws.NewServerWithoutAuth(&conf.WsServer{MaxConnections: 8}, func(message *ws.Message) { ready <- message })
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	served := make(chan error, 1)
	go func() { served <- server.Serve(listener) }()
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		if err := server.Shutdown(ctx); err != nil {
			t.Error(err)
		}
		<-served
	})
	var peers []*websocket.Conn
	for _, identity := range []string{"uid=10&platform=1", "uid=10&platform=5", "uid=20&platform=3", "uid=30&platform=1"} {
		peer, _, err := websocket.DefaultDialer.Dial("ws://"+listener.Addr().String()+"/ws?"+identity, nil)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = peer.Close() })
		peers = append(peers, peer)
		if err := peer.WriteJSON(ws.Stream{Method: "READY"}); err != nil {
			t.Fatal(err)
		}
		select {
		case <-ready:
		case <-time.After(time.Second):
			t.Fatal("websocket registration did not complete")
		}
	}
	return server, peers
}

func TestConsumerDeliversJSONToLocalWebSockets(t *testing.T) {
	server, peers := localDeliveryPeers(t)
	consumer := NewConsumer(NewWebSocketDelivery(server))
	bitmap, err := roaring64.BitmapOf(0, 10, 20, 30).MarshalBinary()
	if err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct {
		name     string
		targets  []int64
		excluded []int64
		want     [4]bool
	}{
		{name: "targeted", targets: []int64{10, 20}, excluded: []int64{20}, want: [4]bool{true, true, false, false}},
		{name: "bitmap", excluded: []int64{10}, want: [4]bool{false, false, true, true}},
	} {
		t.Run(test.name, func(t *testing.T) {
			message := &pb.Message{ConvId: 99, SenderUid: 10, ReceiverUid: 20}
			payload, err := sonic.Marshal(message)
			if err != nil {
				t.Fatal(err)
			}
			envelope := &mq.MQRelay{Message: &mq.MQMessage{MsgId: test.name, Msg: message, TargetUids: test.targets, ExcludedUids: test.excluded}}
			if len(test.targets) == 0 {
				envelope.MemberBitmap = bitmap
			}
			data, err := proto.Marshal(envelope)
			if err != nil {
				t.Fatal(err)
			}
			if err := consumer.Handle(context.Background(), constant.KafkaTopicRelay, &sarama.ConsumerMessage{Key: []byte("99"), Value: data}); err != nil {
				t.Fatal(err)
			}
			for i, peer := range peers {
				if err := peer.WriteMessage(websocket.TextMessage, ws.WS_MSG_BUF_PING); err != nil {
					t.Fatal(err)
				}
				if err := peer.SetReadDeadline(time.Now().Add(time.Second)); err != nil {
					t.Fatal(err)
				}
				if test.want[i] {
					kind, got, err := peer.ReadMessage()
					if err != nil || kind != websocket.TextMessage || string(got) != string(payload) {
						t.Fatalf("peer %d: kind=%d payload=%s error=%v", i, kind, got, err)
					}
				}
				_, got, err := peer.ReadMessage()
				if err != nil || string(got) != ws.METHOD_PONG {
					t.Fatalf("peer %d received an unexpected or duplicate payload: %s error=%v", i, got, err)
				}
			}
		})
	}
}
