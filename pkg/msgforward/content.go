package msgforward

import (
	"fmt"
	"lark/pkg/msgpolicy"

	mq "lark/pkg/proto/pb_mq"
	pb "lark/pkg/proto/pb_msg"
)

// ValidateContent 验证内部消息快照，任务与写入消费者使用同一约束。
func ValidateContent(content *mq.BatchForwardContent) error {
	if content == nil || len(content.Messages) == 0 || len(content.Messages) > MaxSourceItems {
		return fmt.Errorf("invalid forward sources")
	}
	if content.Mode != pb.ForwardMode_FORWARD_MODE_INDIVIDUAL && content.Mode != pb.ForwardMode_FORWARD_MODE_MERGED {
		return fmt.Errorf("invalid forward mode")
	}
	for _, source := range content.Messages {
		if source == nil || source.ConvId == 0 || source.MsgSeq == 0 || source.SrvMsgId == 0 || source.ConvType < 1 || source.ConvType > 3 {
			return fmt.Errorf("invalid forward source position")
		}
		if !msgpolicy.CanForward(source) || len(source.Body) == 0 {
			return fmt.Errorf("invalid forward message snapshot")
		}
		if content.Mode == pb.ForwardMode_FORWARD_MODE_INDIVIDUAL && source.MsgType == pb.MsgType_MSG_TYPE_MENTION_TEXT {
			return fmt.Errorf("individual forward must normalize mention text")
		}
	}
	return nil
}
