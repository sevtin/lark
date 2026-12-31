// This command inspects the isolated integration-test event topic.
package main

import (
	"context"
	"flag"
	"fmt"
	"github.com/IBM/sarama"
	"github.com/bytedance/sonic"
	"google.golang.org/protobuf/proto"
	"lark/pkg/constant"
	"lark/pkg/eventwire"
	event "lark/pkg/proto/pb_event"
	mq "lark/pkg/proto/pb_mq"
	pb "lark/pkg/proto/pb_msg"
	"log"
	"strconv"
	"time"
)

func main() {
	broker := flag.String("broker", "", "isolated test broker")
	topic := flag.String("topic", constant.KafkaTopicMsgStore, "test event topic")
	batchForward := flag.String("batch-forward", "", "validate completion for this batch forward task UUID")
	directRead := flag.Bool("direct-read", false, "validate DirectReadEvent envelopes")
	minimum := flag.Int("minimum", 1, "minimum unique events")
	flag.Parse()
	c := sarama.NewConfig()
	c.Version = sarama.V2_8_0_0
	consumer, err := sarama.NewConsumer([]string{*broker}, c)
	if err != nil {
		log.Fatal(err)
	}
	defer consumer.Close()
	partitions, err := consumer.Partitions(*topic)
	if err != nil {
		log.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	received := make(chan *sarama.ConsumerMessage, 256)
	for _, partition := range partitions {
		claim, err := consumer.ConsumePartition(*topic, partition, sarama.OffsetOldest)
		if err != nil {
			log.Fatal(err)
		}
		defer claim.Close()
		go func() {
			for {
				select {
				case <-ctx.Done():
					return
				case message, ok := <-claim.Messages():
					if !ok {
						return
					}
					select {
					case received <- message:
					case <-ctx.Done():
						return
					}
				}
			}
		}()
	}
	seen := map[string]bool{}
	for len(seen) < *minimum {
		select {
		case <-ctx.Done():
			log.Fatalf("only received %d/%d unique events", len(seen), *minimum)
		case raw := <-received:
			if *batchForward != "" {
				envelope, err := eventwire.Decode(raw.Value, raw.Key)
				if err != nil {
					log.Fatal(err)
				}
				if envelope.Event.EventType != event.EventType_EVENT_TYPE_BATCH_FORWARD_COMPLETED {
					continue
				}
				body := new(event.BatchForwardCompletedEvent)
				if err := proto.Unmarshal(envelope.Event.Body, body); err != nil {
					log.Fatal(err)
				}
				if body.RequestUuid != *batchForward {
					continue
				}
				if body.TargetCount == 0 || body.CompletedTs == 0 || len(envelope.TargetUids) != 1 || envelope.TargetUids[0] != envelope.Event.OperatorUid {
					log.Fatal("invalid batch forward completion")
				}
				seen[strconv.FormatUint(envelope.Event.EventId, 10)] = true
				continue
			}
			if *directRead {
				envelope, err := eventwire.Decode(raw.Value, raw.Key)
				if err != nil {
					log.Fatal(err)
				}
				receipt := new(event.DirectReadEvent)
				if envelope.Event.EventType != event.EventType_EVENT_TYPE_DIRECT_READ || proto.Unmarshal(envelope.Event.Body, receipt) != nil || receipt.ConvId == 0 || receipt.ReadSeq == 0 || receipt.Uid != envelope.Event.OperatorUid || len(envelope.TargetUids) != 1 || envelope.TargetUids[0] == receipt.Uid {
					log.Fatal("invalid direct read receipt")
				}
				seen[strconv.FormatUint(envelope.Event.EventId, 10)] = true
				continue
			}
			envelope := new(mq.MQMessage)
			if err := proto.Unmarshal(raw.Value, envelope); err != nil {
				log.Fatal(err)
			}
			if envelope.MsgId == "" || envelope.Msg == nil || string(raw.Key) != strconv.FormatUint(envelope.Msg.ConvId, 10) {
				log.Fatal("invalid member-version Kafka envelope")
			}
			if envelope.Msg.VisibilityScope == 1 && len(envelope.TargetUids) == 0 {
				log.Fatal("restricted event would broadcast")
			}
			if envelope.Msg.MsgType == pb.MsgType_MSG_TYPE_OPERATION_TIP {
				tip := new(pb.OperationTipMsg)
				if err := sonic.Unmarshal(envelope.Msg.Body, tip); err != nil || tip.Operation == pb.MsgOperation_MSG_OPERATION_UNSPECIFIED {
					log.Fatal("invalid typed operation notification", err)
				}
			}
			seen[envelope.MsgId] = true
		}
	}
	fmt.Printf("PASS: decoded %d unique member-version MQ events\n", len(seen))
}
