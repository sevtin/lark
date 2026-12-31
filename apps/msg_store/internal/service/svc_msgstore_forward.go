package service

import (
	"context"
	"fmt"

	"github.com/bytedance/sonic"
	"gorm.io/gorm"

	"lark/domain/po"
	"lark/pkg/common/xsnowflake"
	"lark/pkg/msgpolicy"
	mq "lark/pkg/proto/pb_mq"
	pb "lark/pkg/proto/pb_msg"
)

func (s *Store) forward(ctx context.Context, tx *gorm.DB, head *po.MessageCommitHead, command *mq.MsgCommand, req *pb.ForwardReq) (*mq.MsgNotification, error) {
	if len(command.ForwardMessages) != len(req.Items) || len(command.ForwardMessages) == 0 {
		return nil, fmt.Errorf("missing authorized forward messages")
	}
	for index, message := range command.ForwardMessages {
		item := req.Items[index]
		if item == nil || !msgpolicy.CanForward(message) || message.ConvId != item.ConvId || message.SrvMsgId != item.SrvMsgId || len(message.Body) == 0 {
			return nil, fmt.Errorf("forward snapshot does not match authorized source")
		}
	}
	body, err := sonic.MarshalString(&pb.MergeMsg{Title: req.Title, Items: command.ForwardMessages})
	if err != nil {
		return nil, err
	}
	seq, event, err := s.allocateSequences(ctx, head, true)
	if err != nil {
		return nil, err
	}
	id := uint64(xsnowflake.NewSnowflakeID())
	now := uint64(s.nowMillis())
	m := forwardMessage(req, command, seq, event, id, now, body)
	if err := s.Messages.CreateTx(ctx, tx, m); err != nil {
		return nil, err
	}
	if err := s.appendMessageState(ctx, tx, head, m, nil); err != nil {
		return nil, err
	}
	if err := s.advanceHead(ctx, tx, head, event); err != nil {
		return nil, err
	}
	return &mq.MsgNotification{MsgSeq: seq, EventSeq: event, SrvMsgId: id}, nil
}

// forwardMessage 统一单会话和批量合并转发的正文、来源、未读及发送者快照语义。
func forwardMessage(req *pb.ForwardReq, command *mq.MsgCommand, seq uint64, event uint64, id uint64, now uint64, body string) *po.Message {
	client := req.CliMsgId
	return &po.Message{
		ConvId:       req.ConvId,
		ConvType:     command.ConvType,
		MsgSeq:       seq,
		SrvMsgId:     id,
		CliMsgId:     &client,
		ReceiverUid:  command.ReceiverUid,
		SenderUid:    uint64(req.Uid),
		SenderName:   command.SenderName,
		SenderAvatar: command.SenderAvatar,
		Source:       uint32(pb.MsgSource_MSG_SOURCE_USER),
		MsgType:      uint32(pb.MsgType_MSG_TYPE_MERGE_FORWARD),
		Body:         body,
		UnreadMode:   msgpolicy.UnreadAllVisible,
		SrvTs:        now,
		ChangeSeq:    event,
	}
}
