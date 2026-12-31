// Package eventwire decodes targeted event MQ envelopes.
package eventwire

import (
	"fmt"
	"math"
	"strconv"

	"google.golang.org/protobuf/proto"

	mq "lark/pkg/proto/pb_mq"
)

// Decode 只检查投递信封；正文校验和接收范围授权由生产者负责。
func Decode(data []byte, key []byte) (*mq.MQEvent, error) {
	message := new(mq.MQEvent)
	if err := proto.Unmarshal(data, message); err != nil {
		return nil, fmt.Errorf("decode event envelope: %w", err)
	}
	if err := validate(message, key); err != nil {
		return nil, err
	}
	return message, nil
}

func validate(message *mq.MQEvent, key []byte) error {
	event := message.Event
	if event == nil || event.EventId == 0 || event.EventType <= 0 || len(event.Body) == 0 {
		return fmt.Errorf("invalid event identity, type or body")
	}
	if string(key) != strconv.FormatUint(event.EventId, 10) {
		return fmt.Errorf("event partition key does not match event_id")
	}
	if len(message.TargetUids) == 0 {
		return fmt.Errorf("event recipients are empty")
	}
	for _, uid := range message.TargetUids {
		if uid == 0 || uid > math.MaxInt64 {
			return fmt.Errorf("event recipient is outside the supported UID range")
		}
	}
	return nil
}
