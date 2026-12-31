package msgforward

import (
	"testing"

	"google.golang.org/protobuf/proto"
	mq "lark/pkg/proto/pb_mq"
	pb "lark/pkg/proto/pb_msg"
)

func TestForwardContentRejectsInvalidInternalSnapshots(t *testing.T) {
	valid := &mq.BatchForwardContent{
		Mode: pb.ForwardMode_FORWARD_MODE_INDIVIDUAL,
		Messages: []*pb.Message{{
			ConvId: 1, ConvType: 2, MsgSeq: 3, SrvMsgId: 4,
			MsgType: pb.MsgType_MSG_TYPE_TEXT,
			Body:    []byte(`{"content":"text"}`),
		}},
	}
	if err := ValidateContent(valid); err != nil {
		t.Fatal(err)
	}
	for _, mutate := range []func(*mq.BatchForwardContent){
		func(c *mq.BatchForwardContent) { c.Mode = pb.ForwardMode_FORWARD_MODE_UNSPECIFIED },
		func(c *mq.BatchForwardContent) { c.Messages = nil },
		func(c *mq.BatchForwardContent) { c.Messages[0] = nil },
		func(c *mq.BatchForwardContent) { c.Messages[0].ForwardParentId = 99 },
		func(c *mq.BatchForwardContent) { c.Messages[0].MsgType = pb.MsgType_MSG_TYPE_MENTION_TEXT },
		func(c *mq.BatchForwardContent) { c.Messages[0].MsgType = pb.MsgType_MSG_TYPE_MERGE_FORWARD },
		func(c *mq.BatchForwardContent) { c.Messages[0].Body = nil },
	} {
		content := proto.Clone(valid).(*mq.BatchForwardContent)
		mutate(content)
		if err := ValidateContent(content); err == nil {
			t.Fatalf("invalid content accepted: %v", content)
		}
	}
}
