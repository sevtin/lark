package service

import (
	"context"
	"lark/domain/repo"
	"lark/pkg/constant"
	"lark/pkg/msgpolicy"
	fdto "lark/pkg/proto/dto_friend"
	dto "lark/pkg/proto/dto_msg"
	pb "lark/pkg/proto/pb_friend"
	msg "lark/pkg/proto/pb_msg"
	"testing"
)

type privateBatchConversations struct{ repo.ConversationRepository }

func (privateBatchConversations) FindAccess(context.Context, []uint64) ([]*dto.Access, error) {
	return []*dto.Access{
		{ConvId: 1, ConvType: 1, PrivateUidLow: 42, PrivateUidHigh: 43, MemberVer: 7},
		{ConvId: 2, ConvType: 1, PrivateUidLow: 42, PrivateUidHigh: 44, MemberVer: 8},
		{ConvId: 3, ConvType: 1, PrivateUidLow: 42, PrivateUidHigh: 42, MemberVer: 9},
		{ConvId: 4, ConvType: 1, PrivateUidLow: 42, PrivateUidHigh: 45},
		{ConvId: 5, ConvType: 2},
	}, nil
}

type privateBatchMembers struct {
	repo.ConversationMemberRepository
}

func (privateBatchMembers) FindAccess(context.Context, []uint64, uint64) ([]*dto.Access, error) {
	return []*dto.Access{{ConvId: 1, MemberUid: 42}, {ConvId: 2, MemberUid: 42}, {ConvId: 3, MemberUid: 42}, {ConvId: 5, MemberUid: 42}}, nil
}

type privateBatchFriends struct {
	repo.FriendRepository
	t     *testing.T
	calls int
}

func (r *privateBatchFriends) FindSending(_ context.Context, uid uint64, peers []uint64) ([]*fdto.Friend, error) {
	r.calls++
	if uid != 42 || len(peers) != 2 {
		r.t.Fatalf("unexpected friendship query: %d %v", uid, peers)
	}
	return []*fdto.Friend{{Uid: 42, FriendUid: 43, Remark: "错误方向"}, {Uid: 43, FriendUid: 42, Remark: "接收方备注"}, {Uid: 42, FriendUid: 44}}, nil
}
func TestPrivateBatchAccessMutualRemarkSelfAndMembership(t *testing.T) {
	friends := &privateBatchFriends{t: t}
	service := &friendService{conversations: privateBatchConversations{}, members: privateBatchMembers{}, friends: friends, blocks: accessBlocks{}}
	resp, err := service.BatchAccess(t.Context(), &pb.BatchAccessReq{Uid: 42, ConvType: 1, ConvIds: []uint64{1, 2, 3, 4, 5}})
	if err != nil || len(resp.Data) != 3 || friends.calls != 1 {
		t.Fatalf("access=%v err=%v", resp, err)
	}
	if resp.Data[0].PrivateSendBlocked || resp.Data[0].ReceiverRemark != "接收方备注" || !resp.Data[1].PrivateSendBlocked || resp.Data[2].PrivateSendBlocked {
		t.Fatal("private send rule or remark direction changed")
	}
}

type restrictedPrivateBatchMembers struct {
	repo.ConversationMemberRepository
	member *dto.Access
}

func (r restrictedPrivateBatchMembers) FindAccess(context.Context, []uint64, uint64) ([]*dto.Access, error) {
	return []*dto.Access{r.member}, nil
}

func TestPrivateBatchAccessPreservesMemberSendingRestrictions(t *testing.T) {
	member := &dto.Access{
		ConvId: 1, MemberUid: 42, BannedRights: constant.ConversationRestrictMedia,
		MinVisibleSeq: 10, MemberClearSeq: 20, AdminRights: 8, Alias: "成员昵称", JoinVer: 6,
	}
	// 此替身同时返回三个私聊，限制成员只保留会话1，好友查询只有一个对端。
	s := &friendService{
		conversations: privateBatchConversations{}, members: restrictedPrivateBatchMembers{member: member},
		friends: privateSingleBatchFriends{}, blocks: accessBlocks{},
	}
	response, err := s.BatchAccess(t.Context(), &pb.BatchAccessReq{Uid: 42, ConvType: 1, ConvIds: []uint64{1}})
	if err != nil || len(response.GetData()) != 1 {
		t.Fatalf("batch access: %v %v", response, err)
	}
	access := response.Data[0]
	if msgpolicy.CanSend(access, msg.MsgType_MSG_TYPE_MERGE_FORWARD) {
		t.Fatal("batch access discarded the member's active media restriction")
	}
	if access.AdminRights != member.AdminRights || access.MinVisibleSeq != member.MinVisibleSeq || access.MemberClearSeq != member.MemberClearSeq || access.Alias != member.Alias || access.JoinVer != member.JoinVer {
		t.Fatalf("batch member snapshot is incomplete: %v", access)
	}
}

type privateSingleBatchFriends struct{ repo.FriendRepository }

func (privateSingleBatchFriends) FindSending(context.Context, uint64, []uint64) ([]*fdto.Friend, error) {
	return []*fdto.Friend{{Uid: 42, FriendUid: 43}, {Uid: 43, FriendUid: 42}}, nil
}

func TestBatchAccessBlacklistBlocksBothDirectionsAndPreservesOtherTargets(t *testing.T) {
	for _, own := range []bool{true, false} {
		blocker, blocked := uint64(43), uint64(42)
		if own {
			blocker, blocked = blocked, blocker
		}
		s := &friendService{conversations: privateBatchConversations{}, members: privateBatchMembers{}, friends: &privateBatchFriends{t: t}, blocks: accessBlocks{blocker: blocker, blocked: blocked}}
		resp, err := s.BatchAccess(t.Context(), &pb.BatchAccessReq{Uid: 42, ConvType: 1, ConvIds: []uint64{1, 2, 3}})
		if err != nil || len(resp.Data) != 3 {
			t.Fatalf("batch=%v error=%v", resp, err)
		}
		if resp.Data[0].PrivateBlocked != own || resp.Data[0].PrivateBlockedBy == own || msgpolicy.CanSend(resp.Data[0], msg.MsgType_MSG_TYPE_TEXT) || resp.Data[2].PrivateBlockedBy || resp.Data[2].PrivateBlocked || !msgpolicy.CanSend(resp.Data[2], msg.MsgType_MSG_TYPE_TEXT) {
			t.Fatalf("incorrect blacklist/self permission: %v", resp)
		}
	}
}
