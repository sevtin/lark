package service

import (
	"context"
	"maps"
	"slices"

	"gorm.io/gorm"

	"lark/domain/po"
	"lark/pkg/common/xsnowflake"
	"lark/pkg/msgpolicy"
	mq "lark/pkg/proto/pb_mq"
	pb "lark/pkg/proto/pb_msg"
)

type sendRecipients struct {
	audience []uint64
}

// 只整理 msg 已验证的名单，不改写用于幂等哈希的请求或读取任何业务状态。
func prepareSendRecipients(req *pb.SendReq, convType uint32) sendRecipients {
	var recipients sendRecipients
	if len(req.VisibleUids) > 0 && msgpolicy.RequiresAudience(convType, msgpolicy.VisibilitySelectedMembers) {
		visible := make(map[uint64]struct{}, len(req.VisibleUids)+1)
		visible[uint64(req.Uid)] = struct{}{}
		for _, uid := range req.VisibleUids {
			visible[uid] = struct{}{}
		}
		recipients.audience = slices.Sorted(maps.Keys(visible))
	}
	return recipients
}

func (s *Store) send(ctx context.Context, tx *gorm.DB, head *po.MessageCommitHead, command *mq.MsgCommand, recipients sendRecipients) (*mq.MsgNotification, error) {
	req := command.GetSend()
	scope := msgpolicy.VisibilityAllMembers
	if len(recipients.audience) > 0 {
		scope = msgpolicy.VisibilitySelectedMembers
	}
	seq, event, err := s.allocateSequences(ctx, head, true)
	if err != nil {
		return nil, err
	}
	id := uint64(xsnowflake.NewSnowflakeID())
	now := uint64(s.nowMillis())
	client := req.CliMsgId
	m := &po.Message{
		ConvId:          req.ConvId,
		ConvType:        command.ConvType,
		MsgSeq:          seq,
		SrvMsgId:        id,
		CliMsgId:        &client,
		RootSeq:         req.RootSeq,
		ReplySeq:        req.ReplySeq,
		ReceiverUid:     command.ReceiverUid,
		SenderUid:       uint64(req.Uid),
		SenderName:      command.SenderName,
		SenderAvatar:    command.SenderAvatar,
		Source:          uint32(pb.MsgSource_MSG_SOURCE_USER),
		MsgType:         uint32(req.MsgType),
		Body:            req.Body,
		VisibilityScope: scope,
		UnreadMode:      msgpolicy.UnreadAllVisible,
		SentTs:          req.SentTs,
		SrvTs:           now,
		ChangeSeq:       event,
	}
	if command.SystemTip {
		m.Source = uint32(pb.MsgSource_MSG_SOURCE_SYSTEM)
		m.UnreadMode = msgpolicy.UnreadNone
		m.CliMsgId = nil
	}
	if err := s.Messages.CreateTx(ctx, tx, m); err != nil {
		return nil, err
	}
	var rules []po.MessageUserRule
	if len(recipients.audience) > 0 {
		rules = make([]po.MessageUserRule, 0, len(recipients.audience))
		for _, uid := range recipients.audience {
			rules = append(rules, po.MessageUserRule{ConvId: req.ConvId, MsgSeq: seq, Uid: uid})
		}
		if err := s.Rules.CreateManyTx(ctx, tx, rules); err != nil {
			return nil, err
		}
	}
	if err := s.appendMessageState(ctx, tx, head, m, rules); err != nil {
		return nil, err
	}
	if err := s.advanceHead(ctx, tx, head, event); err != nil {
		return nil, err
	}
	return &mq.MsgNotification{
		MsgSeq: seq, EventSeq: event, SrvMsgId: id,
		VisibilityScope: scope, VisibleUids: recipients.audience,
	}, nil
}
