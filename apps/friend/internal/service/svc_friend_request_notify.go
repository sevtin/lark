package service

import (
	"context"
	"log/slog"

	"lark/domain/po"
	"lark/pkg/constant"
	event "lark/pkg/proto/pb_event"
	msgpb "lark/pkg/proto/pb_msg"
)

// notifyRequest 在关系事务提交后发送提示或申请事件；投递失败不回滚关系。
func (s *friendService) notifyRequest(ctx context.Context, row *po.FriendRequest, convID uint64, memberVer uint64) {
	if convID != 0 {
		s.relationTips.Send(ctx, convID, constant.ConversationTypePrivate, memberVer,
			msgpb.MsgOperation_MSG_OPERATION_FRIEND_ESTABLISHED, row.SenderUid,
			[]uint64{row.ReceiverUid}, row.CreatedTs)
	}
	if row.Status != constant.SocialRequestPending {
		return
	}
	body := &event.FriendRequestEvent{
		RequestId:   row.RequestId,
		SenderUid:   row.SenderUid,
		ReceiverUid: row.ReceiverUid,
		RequestMsg:  row.RequestMsg,
		Source:      row.Source,
		Status:      row.Status,
		CreatedTs:   row.CreatedTs,
		UpdatedTs:   row.UpdatedTs,
	}
	if err := s.events.Send(ctx, []uint64{row.ReceiverUid}, row.SenderUid,
		event.EventType_EVENT_TYPE_FRIEND_REQUEST, body); err != nil {
		slog.Error("publish friend request event", "request_id", row.RequestId, "error", err)
	}
}
