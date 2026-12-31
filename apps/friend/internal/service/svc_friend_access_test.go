package service

import (
	"context"
	"errors"
	"testing"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"
	"gorm.io/gorm"

	"lark/apps/internal/socialtest"
	"lark/domain/query"
	"lark/domain/repo"
	"lark/pkg/constant"
	"lark/pkg/msgpolicy"
	fdto "lark/pkg/proto/dto_friend"
	dto "lark/pkg/proto/dto_msg"
	pb "lark/pkg/proto/pb_friend"
)

type accessProjection struct {
	inactive bool
	data     *dto.Access
	err      error
}

func activePrivateAccess() accessProjection {
	return accessProjection{data: &dto.Access{
		ConvId: 9, ConvType: constant.ConversationTypePrivate,
		PrivateUidLow: 10, PrivateUidHigh: 20, MemberVer: 27, ClearSeq: 8,
	}}
}

func (r accessProjection) Get(_ context.Context, _ uint64, uid uint64) (*dto.Access, error) {
	if r.err != nil {
		return nil, r.err
	}
	data := proto.Clone(r.data).(*dto.Access)
	if !r.inactive {
		data.MemberUid = uid
	}
	data.Role = 2
	data.MinVisibleSeq = 11
	data.MemberClearSeq = 12
	return data, nil
}

func TestAccessValidatesTypeAndMembership(t *testing.T) {
	service := &friendService{privateAccess: activePrivateAccess(), friends: accessFriends{mutual: true}, blocks: accessBlocks{}}
	result, err := service.Access(context.Background(), &pb.AccessReq{Uid: 10, ConvId: 9, ConvType: 2})
	if err != nil || result.Code != constant.MSG_RESULT_INVALID_ARGUMENT {
		t.Fatalf("accepted wrong type: %v %v", result, err)
	}
	result, err = service.Access(context.Background(), &pb.AccessReq{Uid: 10, ConvId: 9, ConvType: 1})
	if err != nil || result.Code != 0 || result.Data.MemberUid != 10 || result.Data.MemberVer != 27 || result.Data.MinVisibleSeq != 11 || result.Data.MemberClearSeq != 12 {
		t.Fatalf("lost permission/history projection: %v %v", result, err)
	}
	service.privateAccess = accessProjection{inactive: true, data: &dto.Access{ConvId: 9, ConvType: 1, PrivateUidLow: 10, PrivateUidHigh: 20}}
	result, err = service.Access(context.Background(), &pb.AccessReq{Uid: 10, ConvId: 9, ConvType: 1})
	if err != nil || result.Code != constant.MSG_RESULT_PERMISSION_DENIED {
		t.Fatalf("inactive member accepted: %v %v", result, err)
	}
}

type accessFriends struct {
	repo.FriendRepository
	mutual bool
	err    error
}

func (r accessFriends) IsMutual(context.Context, uint64, uint64) (bool, error) {
	return r.mutual, r.err
}

func TestAccessSeparatesSendingFromHistoryAfterFriendDeletion(t *testing.T) {
	for _, uid := range []int64{10, 20} {
		for _, mutual := range []bool{false, true} {
			s := &friendService{privateAccess: activePrivateAccess(), friends: accessFriends{mutual: mutual}, blocks: accessBlocks{}}
			resp, err := s.Access(t.Context(), &pb.AccessReq{Uid: uid, ConvId: 9, ConvType: 1})
			if err != nil || resp.Code != 0 || resp.Data.PrivateSendBlocked == mutual || resp.Data.MinVisibleSeq != 11 {
				t.Fatalf("access: %v %v", resp, err)
			}
			if msgpolicy.CanSend(resp.Data, 1) != mutual {
				t.Fatalf("wrong sending permission for uid=%d mutual=%v", uid, mutual)
			}
		}
	}
	s := &friendService{privateAccess: activePrivateAccess(), friends: accessFriends{err: errors.New("database unavailable")}, blocks: accessBlocks{}}
	if resp, err := s.Access(t.Context(), &pb.AccessReq{Uid: 10, ConvId: 9, ConvType: 1}); resp != nil || status.Code(err) != codes.Internal {
		t.Fatalf("must fail closed: %v %v", resp, err)
	}
	// 收藏消息不依赖好友关系。
	s.privateAccess = accessProjection{data: &dto.Access{ConvId: 9, ConvType: 1, PrivateUidLow: 10, PrivateUidHigh: 10}}
	s.friends = nil
	if resp, err := s.Access(t.Context(), &pb.AccessReq{Uid: 10, ConvId: 9, ConvType: 1}); err != nil || resp.Code != 0 || resp.Data.PrivateSendBlocked {
		t.Fatalf("self chat blocked: %v %v", resp, err)
	}
}

func TestReadOnlyAccessRetainsBoundsWithoutSendingQuery(t *testing.T) {
	s := &friendService{
		privateAccess: activePrivateAccess(),

		// An unexpected friendship query panics instead of silently succeeding.
		friends: nil,
	}
	resp, err := s.Access(t.Context(), &pb.AccessReq{Uid: 10, ConvId: 9, ConvType: 1, ReadOnly: true})
	if err != nil || resp.Code != 0 || resp.Data.MemberUid != 10 || resp.Data.MemberVer != 27 || resp.Data.ClearSeq != 8 || resp.Data.MinVisibleSeq != 11 || resp.Data.MemberClearSeq != 12 || msgpolicy.CanSend(resp.Data, 1) {
		t.Fatalf("lost live visibility bounds or authorized sending: %v %v", resp, err)
	}
	s.privateAccess = accessProjection{inactive: true, data: &dto.Access{ConvId: 9, ConvType: 1, PrivateUidLow: 10, PrivateUidHigh: 20}}
	resp, err = s.Access(t.Context(), &pb.AccessReq{Uid: 10, ConvId: 9, ConvType: 1, ReadOnly: true})
	if err != nil || resp.Code != constant.MSG_RESULT_PERMISSION_DENIED || resp.Data != nil {
		t.Fatalf("read-only bypassed membership: %v %v", resp, err)
	}
	s.privateAccess = activePrivateAccess()
	resp, err = s.Access(t.Context(), &pb.AccessReq{Uid: 30, ConvId: 9, ConvType: 1, ReadOnly: true})
	if err != nil || resp.Code != constant.MSG_RESULT_PERMISSION_DENIED || resp.Data != nil {
		t.Fatalf("read-only bypassed private ownership: %v %v", resp, err)
	}
}

type senderRelation struct {
	repo.FriendRepository
	sender, receiver uint64
}

func (r *senderRelation) SendingRelation(_ context.Context, sender, receiver uint64) (bool, string, error) {
	r.sender, r.receiver = sender, receiver
	return true, "接收方备注", nil
}

func TestAccessRequestsReceiverRemarkInBothDirections(t *testing.T) {
	for _, uid := range []int64{10, 20} {
		relation := new(senderRelation)
		s := &friendService{privateAccess: activePrivateAccess(), friends: relation, blocks: accessBlocks{}}
		result, err := s.Access(t.Context(), &pb.AccessReq{ConvId: 9, Uid: uid, ConvType: 1, IncludeRemark: true})
		if err != nil || result.GetData().GetReceiverRemark() != "接收方备注" || relation.sender != uint64(uid) || relation.receiver != uint64(30-uid) {
			t.Fatalf("direction %d: %v %v %v", uid, relation, result, err)
		}
	}
}

func TestPrivateAccessQueryFailure(t *testing.T) {
	req := &pb.AccessReq{Uid: 10, ConvId: 9, ConvType: 1, ReadOnly: true}
	s := &friendService{privateAccess: accessProjection{err: gorm.ErrRecordNotFound}}
	resp, err := s.Access(t.Context(), req)
	if err != nil || resp.Code != constant.MSG_RESULT_NOT_FOUND || resp.Data != nil {
		t.Fatalf("missing conversation: %v %v", resp, err)
	}
	s.privateAccess = accessProjection{err: errors.New("unavailable")}
	if resp, err = s.Access(t.Context(), req); resp != nil || status.Code(err) != codes.Internal {
		t.Fatalf("query failure: %v %v", resp, err)
	}
}

func TestPrivateAccessLiveMembership(t *testing.T) {
	chat, _ := socialtest.Databases(t)
	s := &friendService{privateAccess: query.NewPrivateAccessQuery(chat)}
	if err := chat.Exec("INSERT INTO conversation(conv_id,creator_uid,conv_type,private_uid_low,private_uid_high,clear_seq,member_ver) VALUES(9,10,?,10,20,5,11)", constant.ConversationTypePrivate).Error; err != nil {
		t.Fatal(err)
	}
	if err := chat.Exec("INSERT INTO conversation_member(conv_id,member_uid,clear_seq,min_visible_seq,join_ver,member_ver) VALUES(9,10,7,4,6,8),(9,20,12,9,10,11)").Error; err != nil {
		t.Fatal(err)
	}
	req := &pb.AccessReq{Uid: 10, ConvId: 9, ConvType: constant.ConversationTypePrivate, ReadOnly: true}
	resp, err := s.Access(t.Context(), req)
	if err != nil || resp.GetData() == nil {
		t.Fatalf("access: %v %v", resp, err)
	}
	a := resp.Data
	if a.MemberUid != 10 || a.ClearSeq != 5 || a.MemberClearSeq != 7 || a.MinVisibleSeq != 4 || a.JoinVer != 6 || a.MemberVer != 11 || !a.PrivateSendBlocked {
		t.Fatalf("wrong access boundaries: %v", a)
	}
	if err := chat.Exec("UPDATE conversation_member SET member_status=? WHERE conv_id=9 AND member_uid=10", constant.ConversationMemberRemoved).Error; err != nil {
		t.Fatal(err)
	}
	resp, err = s.Access(t.Context(), req)
	if err != nil || resp.Code != constant.MSG_RESULT_PERMISSION_DENIED || resp.Data != nil {
		t.Fatalf("removed member: %v %v", resp, err)
	}
	if err := chat.Exec("UPDATE conversation SET deleted_ts=1 WHERE conv_id=9").Error; err != nil {
		t.Fatal(err)
	}
	resp, err = s.Access(t.Context(), req)
	if err != nil || resp.Code != constant.MSG_RESULT_NOT_FOUND || resp.Data != nil {
		t.Fatalf("deleted conversation: %v %v", resp, err)
	}
}

// accessBlocks 返回本人和候选接收方之间两个方向的有效黑名单。
type accessBlocks struct {
	repo.UserBlockRepository
	blocker uint64
	blocked uint64
	err     error
}

func (r accessBlocks) FindSendingBlocks(_ context.Context, uid uint64, candidates []uint64) ([]*fdto.UserBlock, error) {
	if r.err != nil {
		return nil, r.err
	}
	for _, candidate := range candidates {
		if (uid == r.blocker && candidate == r.blocked) || (uid == r.blocked && candidate == r.blocker) {
			return []*fdto.UserBlock{{Uid: r.blocker, BlockedUid: r.blocked}}, nil
		}
	}
	return nil, nil
}
func (r accessBlocks) GetTx(_ context.Context, _ *gorm.DB, uid uint64, target uint64) (*fdto.UserBlock, error) {
	if uid == r.blocker && target == r.blocked {
		return &fdto.UserBlock{}, nil
	}
	return nil, gorm.ErrRecordNotFound
}
func TestAccessBlacklistBlocksBothDirectionsAndFailsClosed(t *testing.T) {
	for _, uid := range []int64{10, 20} {
		s := &friendService{privateAccess: activePrivateAccess(), friends: accessFriends{mutual: true}, blocks: accessBlocks{blocker: 10, blocked: 20}}
		resp, err := s.Access(t.Context(), &pb.AccessReq{Uid: uid, ConvId: 9, ConvType: 1})
		if err != nil || resp.Code != 0 || resp.Data.PrivateBlockedBy != (uid == 20) || resp.Data.PrivateBlocked != (uid == 10) || msgpolicy.CanSend(resp.Data, 1) {
			t.Fatalf("uid=%d access=%v error=%v", uid, resp, err)
		}
		if uid == 20 && msgpolicy.SendDeniedMessage(resp.Data) != "对方拒绝接收你的消息" {
			t.Fatal("blacklist returned friendship deletion message")
		}
	}
	s := &friendService{privateAccess: activePrivateAccess(), friends: accessFriends{mutual: true}, blocks: accessBlocks{err: errors.New("blacklist unavailable")}}
	if resp, err := s.Access(t.Context(), &pb.AccessReq{Uid: 20, ConvId: 9, ConvType: 1}); resp != nil || status.Code(err) != codes.Internal {
		t.Fatalf("blacklist failure authorized sending: %v %v", resp, err)
	}
}
