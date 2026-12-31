package funding

import (
	"context"
	"errors"
	"fmt"

	friendclient "lark/apps/friend/client"
	groupclient "lark/apps/group/client"
	historyclient "lark/apps/history/client"
	"lark/apps/internal/convaccess"
	userclient "lark/apps/user/client"
	"lark/pkg/constant"
	"lark/pkg/msgpolicy"
	history "lark/pkg/proto/pb_history"
	mq "lark/pkg/proto/pb_mq"
	pb "lark/pkg/proto/pb_msg"
	user "lark/pkg/proto/pb_user"
)

var (
	ErrPermission    = errors.New("current conversation does not authorize this funding operation")
	ErrScopeDisabled = errors.New("funding supports private and group conversations only")
	ErrEpochChanged  = errors.New("original funding message epoch changed")
)

// Snapshot保存实时鉴权后的固定会话身份，不能由HTTP直接构造。
type Snapshot struct {
	ConvID       uint64
	ConvType     uint32
	SenderUID    uint64
	ReceiverUID  uint64
	MemberVer    uint64
	SenderName   string
	SenderAvatar string
	Epoch        string
}

type Authorizer struct {
	routing *convaccess.Router
	users   userclient.UserClient
	history historyclient.MessageQueryClient
}

func NewAuthorizer(friends friendclient.FriendClient, users userclient.UserClient, history historyclient.MessageQueryClient, groups groupclient.GroupClient) *Authorizer {
	return &Authorizer{routing: convaccess.New(friends, groups), users: users, history: history}
}
func (a *Authorizer) Epoch(ctx context.Context) (string, error) {
	response, err := a.history.MessageSources(ctx, &history.MessageSourcesReq{VersionsOnly: true})
	if err != nil {
		return "", fmt.Errorf("read funding message epoch: %w", err)
	}
	if response == nil || response.Code != 0 || response.Data == nil || response.Data.Epoch == "" {
		return "", errors.New("funding message epoch is unavailable")
	}
	return response.Data.Epoch, nil
}
func (a *Authorizer) Prepare(ctx context.Context, uid int64, convID uint64, convType uint32, receiver uint64) (*Snapshot, error) {
	if uid <= 0 || convID == 0 {
		return nil, ErrPermission
	}
	if convType != constant.ConversationTypePrivate && convType != constant.ConversationTypeGroup {
		return nil, ErrScopeDisabled
	}
	access, err := a.routing.SendAccess(ctx, uid, convID, convType, false)
	if err != nil {
		return nil, err
	}
	if access.Code != 0 || !msgpolicy.CanSend(access.Data, pb.MsgType_MSG_TYPE_TEXT) {
		return nil, ErrPermission
	}
	data := access.Data
	peer := receiver
	if convType == constant.ConversationTypePrivate {
		peer = data.PrivateUidLow
		if peer == uint64(uid) {
			peer = data.PrivateUidHigh
		}
		if peer == 0 || peer == uint64(uid) || receiver != 0 && receiver != peer {
			return nil, ErrPermission
		}
	} else if receiver != 0 {
		if receiver == uint64(uid) {
			return nil, ErrPermission
		}
		members, err := a.routing.ValidateMembers(ctx, uid, convID, convType, []uint64{receiver})
		if err != nil {
			return nil, err
		}
		if members.Code != 0 || len(members.Members) != 1 || members.Members[0].MemberUid != receiver {
			return nil, ErrPermission
		}
		latest, err := a.routing.SendAccess(ctx, uid, convID, convType, false)
		if err != nil {
			return nil, err
		}
		if latest.Code != 0 || !msgpolicy.CanSend(latest.Data, pb.MsgType_MSG_TYPE_TEXT) {
			return nil, ErrPermission
		}
		data = latest.Data
	}

	display, err := a.users.SenderDisplay(ctx, &user.SenderDisplayReq{Uid: uid})
	if err != nil {
		return nil, fmt.Errorf("read funding sender display: %w", err)
	}
	if display == nil || display.Code != 0 || display.Data == nil {
		return nil, errors.New("funding sender display is unavailable")
	}
	epoch, err := a.Epoch(ctx)
	if err != nil {
		return nil, err
	}
	name := msgpolicy.SenderName(data, display.Data.Nickname)
	return &Snapshot{ConvID: convID, ConvType: convType, SenderUID: uint64(uid), ReceiverUID: peer, MemberVer: data.MemberVer, SenderName: name, SenderAvatar: display.Data.AvatarSmall, Epoch: epoch}, nil
}

// ClaimAccess不根据卡片授予资格；确认当前关系、原双方和原消息代次。
func (a *Authorizer) ClaimAccess(ctx context.Context, uid int64, original *mq.MQFundingEvent) error {
	if original == nil || original.Conversation == nil || uid <= 0 || (original.Conversation.ReceiverUid != 0 && original.Conversation.ReceiverUid != uint64(uid)) {
		return ErrPermission
	}
	access, err := a.routing.Access(ctx, uid, original.Conversation.ConvId, original.Conversation.ConvType)
	if err != nil {
		return err
	}
	if access.Code != 0 || access.Data.PrivateSendBlocked || access.Data.ConvStatus != 0 {
		return ErrPermission
	}
	if original.Conversation.ConvType == constant.ConversationTypeGroup {
		if access.Data.JoinVer == 0 || access.Data.JoinVer > original.Conversation.MemberVer {
			return ErrPermission
		}
	} else {
		low, high := access.Data.PrivateUidLow, access.Data.PrivateUidHigh
		if !((low == original.Conversation.SenderUid && high == uint64(uid)) || (high == original.Conversation.SenderUid && low == uint64(uid))) {
			return ErrPermission
		}
	}

	epoch, err := a.Epoch(ctx)
	if err != nil {
		return err
	}
	if epoch != original.ServerEpoch {
		return ErrEpochChanged
	}
	return nil
}

func (s *Snapshot) Conversation() *mq.FundingConversation {
	return &mq.FundingConversation{ConvId: s.ConvID, ConvType: s.ConvType, SenderUid: s.SenderUID, ReceiverUid: s.ReceiverUID, MemberVer: s.MemberVer, SenderName: s.SenderName, SenderAvatar: s.SenderAvatar}
}
