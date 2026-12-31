package service

import (
	"context"
	"slices"
	"testing"

	"google.golang.org/grpc"
	groupclient "lark/apps/group/client"
	groupdto "lark/pkg/proto/dto_group"
	dto "lark/pkg/proto/dto_red"
	group "lark/pkg/proto/pb_group"
	mq "lark/pkg/proto/pb_mq"
	pb "lark/pkg/proto/pb_red"
)

type envelopeDisplayGroup struct {
	groupclient.GroupClient
	ids []uint64
}

func (g *envelopeDisplayGroup) MemberDisplays(_ context.Context, req *group.MemberDisplaysReq, _ ...grpc.CallOption) (*group.MemberDisplaysResp, error) {
	g.ids = slices.Clone(req.MemberUids)
	return &group.MemberDisplaysResp{Data: []*groupdto.MemberSearchItem{
		{MemberUid: 10, Alias: "群主昵称", Nickname: "个人名称", AvatarSmall: "sender.png"},
		{MemberUid: 20, Alias: "小王在群里", Nickname: "小王", AvatarSmall: "wang.png"},
		{MemberUid: 30, Nickname: "小林", AvatarSmall: "lin.png"},
	}}, nil
}
func TestEnvelopeDetailResolvesOnlyVisibleParticipantsAndPrefersGroupAlias(t *testing.T) {
	groups := new(envelopeDisplayGroup)
	s := &redService{d: Dependencies{Groups: groups}}
	own := &dto.ClaimView{ReceiverUid: 20}
	data := &pb.EnvelopeData{Envelope: &dto.EnvelopeView{SenderUid: 10, ConvId: 40}, Claims: []*dto.ClaimView{own, {ReceiverUid: 30}}, MyClaim: own}
	original := &mq.MQFundingEvent{Conversation: &mq.FundingConversation{ConvType: 2, SenderName: "旧名称"}}
	if err := s.fillDetailDisplay(t.Context(), 20, original, data); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(groups.ids, []uint64{10, 20, 30}) || data.SenderName != "群主昵称" || data.SenderAvatar != "sender.png" || own.ReceiverName != "小王在群里" || own.ReceiverAvatar != "wang.png" || data.Claims[1].ReceiverName != "小林" {
		t.Fatalf("bad display: %v ids=%v", data, groups.ids)
	}
	// 已失去群资格的领取者详情只有本人，不能为展示而扩展其他领取人。
	data.Claims = []*dto.ClaimView{own}
	if err := s.fillDetailDisplay(t.Context(), 20, original, data); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(groups.ids, []uint64{10, 20}) {
		t.Fatalf("expanded visibility: %v", groups.ids)
	}
}

func TestEnvelopeDetailPrivateRemarkOnlyVisibleToReceiver(t *testing.T) {
	s := new(redService)
	original := &mq.MQFundingEvent{Conversation: &mq.FundingConversation{
		ConvType: 1, SenderUid: 10, ReceiverUid: 20,
		SenderName: "收款人的私人备注", SenderAvatar: "sender.png",
	}}
	for _, uid := range []uint64{10, 20} {
		data := new(pb.EnvelopeData)
		if err := s.fillDetailDisplay(t.Context(), uid, original, data); err != nil {
			t.Fatal(err)
		}
		want := ""
		if uid == 20 {
			want = original.Conversation.SenderName
		}
		if data.SenderName != want || data.SenderAvatar != "sender.png" {
			t.Fatalf("viewer %d received unexpected display: %v", uid, data)
		}
	}
	if original.Conversation.SenderName != "收款人的私人备注" {
		t.Fatal("viewer filtering modified the shared funding snapshot")
	}
}
