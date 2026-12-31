package funding

import (
	"context"
	"google.golang.org/grpc"
	friendclient "lark/apps/friend/client"
	groupclient "lark/apps/group/client"
	historyclient "lark/apps/history/client"
	userclient "lark/apps/user/client"
	"lark/pkg/constant"
	access "lark/pkg/proto/dto_msg"
	userdto "lark/pkg/proto/dto_user"
	friend "lark/pkg/proto/pb_friend"
	group "lark/pkg/proto/pb_group"
	history "lark/pkg/proto/pb_history"
	user "lark/pkg/proto/pb_user"
	"testing"
)

type displayFriend struct {
	friendclient.FriendClient
	data *access.Access
}

func (c displayFriend) Access(context.Context, *friend.AccessReq, ...grpc.CallOption) (*friend.AccessResp, error) {
	return &friend.AccessResp{Data: c.data}, nil
}

type displayGroup struct {
	groupclient.GroupClient
	data *access.Access
}

func (c displayGroup) Access(context.Context, *group.AccessReq, ...grpc.CallOption) (*group.AccessResp, error) {
	return &group.AccessResp{Data: c.data}, nil
}

type displayUser struct{ userclient.UserClient }

func (displayUser) SenderDisplay(context.Context, *user.SenderDisplayReq, ...grpc.CallOption) (*user.SenderDisplayResp, error) {
	return &user.SenderDisplayResp{Data: &userdto.UserDisplay{Nickname: "公开昵称", AvatarSmall: "avatar.png"}}, nil
}

type displayHistory struct {
	historyclient.MessageQueryClient
}

func (displayHistory) MessageSources(context.Context, *history.MessageSourcesReq, ...grpc.CallOption) (*history.MessageSourcesResp, error) {
	return &history.MessageSourcesResp{Data: &history.MessageSourcesData{Epoch: "epoch"}}, nil
}
func TestFundingSenderDisplayUsesConversationNameRules(t *testing.T) {
	for _, tc := range []struct {
		name                string
		kind                uint32
		alias, remark, want string
	}{
		{name: "group nickname", kind: constant.ConversationTypeGroup, alias: "群内昵称", want: "群内昵称"},
		{name: "group fallback", kind: constant.ConversationTypeGroup, want: "公开昵称"},
		{name: "private remark", kind: constant.ConversationTypePrivate, alias: "不适用的群名", remark: "好友备注", want: "好友备注"},
		{name: "private nickname", kind: constant.ConversationTypePrivate, alias: "不适用的群名", want: "公开昵称"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			data := &access.Access{ConvId: 30, ConvType: tc.kind, MemberUid: 10, MemberVer: 1, PrivateUidLow: 10, PrivateUidHigh: 20, Alias: tc.alias, ReceiverRemark: tc.remark}
			a := NewAuthorizer(displayFriend{data: data}, displayUser{}, displayHistory{}, displayGroup{data: data})
			snapshot, err := a.Prepare(t.Context(), 10, 30, tc.kind, 0)
			if err != nil {
				t.Fatal(err)
			}
			if snapshot.SenderName != tc.want || snapshot.SenderAvatar != "avatar.png" {
				t.Fatalf("want=%s got=%v", tc.want, snapshot)
			}
		})
	}
}
