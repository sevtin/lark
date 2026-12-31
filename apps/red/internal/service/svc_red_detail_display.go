package service

import (
	"context"
	"fmt"
	"strconv"

	"lark/pkg/constant"
	dto "lark/pkg/proto/dto_red"
	group "lark/pkg/proto/pb_group"
	mq "lark/pkg/proto/pb_mq"
	pb "lark/pkg/proto/pb_red"
)

// fillDetailDisplay在资金只读事务结束后，仅补充已授权明细的展示资料。
func (s *redService) fillDetailDisplay(ctx context.Context, uid uint64, original *mq.MQFundingEvent, data *pb.EnvelopeData) error {
	data.ConvType = original.Conversation.ConvType
	data.SenderName = original.Conversation.SenderName
	data.SenderAvatar = original.Conversation.SenderAvatar
	// 私聊名称可能是接收方的私人备注，与消息读取保持相同的查看者边界。
	if data.ConvType == constant.ConversationTypePrivate && uid != original.Conversation.ReceiverUid {
		data.SenderName = ""
	}
	if data.ConvType != constant.ConversationTypeGroup {
		return nil
	}
	ids := []uint64{data.Envelope.SenderUid}
	seen := map[uint64]bool{data.Envelope.SenderUid: true}
	for _, claim := range data.Claims {
		if !seen[claim.ReceiverUid] {
			ids = append(ids, claim.ReceiverUid)
			seen[claim.ReceiverUid] = true
		}
	}
	response, err := s.d.Groups.MemberDisplays(ctx, &group.MemberDisplaysReq{ConvId: data.Envelope.ConvId, MemberUids: ids})
	if err != nil {
		return fmt.Errorf("read envelope participant displays: %w", err)
	}
	if response == nil || response.Code != 0 {
		return fmt.Errorf("envelope participant displays unavailable")
	}
	type display struct{ name, avatar string }
	displays := make(map[uint64]display, len(ids))
	for _, member := range response.Data {
		if !seen[member.MemberUid] {
			continue
		}
		name := member.Alias
		if name == "" {
			name = member.Nickname
		}
		if name == "" {
			name = strconv.FormatUint(member.MemberUid, 10)
		}
		displays[member.MemberUid] = display{name, member.AvatarSmall}
	}
	if sender, ok := displays[data.Envelope.SenderUid]; ok {
		data.SenderName, data.SenderAvatar = sender.name, sender.avatar
	}
	fill := func(claim *dto.ClaimView) {
		if claim == nil {
			return
		}
		profile, ok := displays[claim.ReceiverUid]
		if ok {
			claim.ReceiverName, claim.ReceiverAvatar = profile.name, profile.avatar
		} else {
			claim.ReceiverName = strconv.FormatUint(claim.ReceiverUid, 10)
		}
	}
	for _, claim := range data.Claims {
		fill(claim)
	}
	fill(data.MyClaim)
	return nil
}
