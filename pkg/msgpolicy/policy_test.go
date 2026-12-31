package msgpolicy

import (
	"testing"

	dto "lark/pkg/proto/dto_msg"
	pb "lark/pkg/proto/pb_msg"
)

const nowMillis uint64 = 1_000_000_000

func TestMentionsShareAllIntentAndDeduplicateTargets(t *testing.T) {
	body := `{"content":"@all @a @a","mentions":[{"uid":"0","offset":0,"length":4},{"uid":"42","offset":5,"length":2},{"uid":"42","offset":8,"length":2}]}`
	uids, all, err := Body(pb.MsgType_MSG_TYPE_MENTION_TEXT, body)
	if err != nil || !all || len(uids) != 1 || uids[0] != 42 {
		t.Fatalf("%v %v %v", uids, all, err)
	}
	for _, body := range []string{
		`{"content":"😀x","mentions":[{"uid":"42","offset":1,"length":1}]}`,
		`{"content":"abc","mentions":[{"uid":"42","offset":0,"length":2},{"uid":"0","offset":1,"length":2}]}`,
		`{"content":"abc","mentions":[{"uid":"42","offset":3,"length":1}]}`,
	} {
		if _, _, err := Body(pb.MsgType_MSG_TYPE_MENTION_TEXT, body); err == nil {
			t.Fatal("accepted invalid mention range", body)
		}
	}
}
func TestPermissionAndHistoryBoundaries(t *testing.T) {
	a := &dto.Access{ConvType: 2, Permissions: 1, MinVisibleSeq: 4, ClearSeq: 3, MemberClearSeq: 4}
	if canSendAt(a, pb.MsgType_MSG_TYPE_TEXT, nowMillis) {
		t.Fatal("ignored global text restriction")
	}
	if !canSendAt(a, pb.MsgType_MSG_TYPE_IMAGE, nowMillis) {
		t.Fatal("text restriction incorrectly forbids media")
	}
	if InHistory(a, 4) || !InHistory(a, 5) {
		t.Fatal("incorrect inclusive/exclusive history boundaries")
	}
	a.ConvStatus = 1
	a.Role = 2
	if canSendAt(a, pb.MsgType_MSG_TYPE_TEXT, nowMillis) || canPinAt(a, nowMillis) {
		t.Fatal("owner bypassed closed-conversation state")
	}
}

func TestAdministratorExplicitMute(t *testing.T) {
	for _, test := range []struct {
		name    string
		rights  uint64
		until   uint64
		typ     pb.MsgType
		allowed bool
	}{
		{name: "global mute exemption", typ: pb.MsgType_MSG_TYPE_TEXT, allowed: true},
		{name: "permanent personal mute", rights: 3, typ: pb.MsgType_MSG_TYPE_TEXT},
		{name: "active personal mute", rights: 3, until: nowMillis + 1, typ: pb.MsgType_MSG_TYPE_IMAGE},
		{name: "expires at current time", rights: 3, until: nowMillis, typ: pb.MsgType_MSG_TYPE_TEXT, allowed: true},
		{name: "expired personal mute", rights: 3, until: nowMillis - 1, typ: pb.MsgType_MSG_TYPE_TEXT, allowed: true},
		{name: "text mute leaves media", rights: 1, typ: pb.MsgType_MSG_TYPE_IMAGE, allowed: true},
		{name: "media mute leaves text", rights: 2, typ: pb.MsgType_MSG_TYPE_TEXT, allowed: true},
		{name: "text mute includes mentions", rights: 1, typ: pb.MsgType_MSG_TYPE_MENTION_TEXT},
		{name: "media mute includes forwards", rights: 2, typ: pb.MsgType_MSG_TYPE_MERGE_FORWARD},
	} {
		t.Run(test.name, func(t *testing.T) {
			a := &dto.Access{ConvType: 2, Role: 1, Permissions: 3, BannedRights: test.rights, BannedUntilTs: test.until}
			if got := canSendAt(a, test.typ, nowMillis); got != test.allowed {
				t.Fatalf("CanSend=%v, want %v", got, test.allowed)
			}
		})
	}
	// Transferring ownership may leave old member restriction fields; the owner retains full rights.
	owner := &dto.Access{ConvType: 2, Role: 2, Permissions: 3, BannedRights: 3}
	if !canSendAt(owner, pb.MsgType_MSG_TYPE_TEXT, nowMillis) {
		t.Fatal("new owner inherited a member mute")
	}
	owner.ConvStatus = 1
	if canSendAt(owner, pb.MsgType_MSG_TYPE_TEXT, nowMillis) {
		t.Fatal("closed group allowed owner to send")
	}
}

func TestPrivateFriendshipBlocksAllSendingBeforeRoleBypass(t *testing.T) {
	for _, role := range []uint32{0, 1, 2} {
		for _, typ := range []pb.MsgType{pb.MsgType_MSG_TYPE_TEXT, pb.MsgType_MSG_TYPE_IMAGE, pb.MsgType_MSG_TYPE_MERGE_FORWARD} {
			access := &dto.Access{ConvType: 1, Role: role, PrivateSendBlocked: true}
			if CanSend(access, typ) {
				t.Fatalf("deleted friendship allowed role=%d type=%v", role, typ)
			}
			access.PrivateSendBlocked = false
			if !CanSend(access, typ) {
				t.Fatalf("restored friendship blocked role=%d type=%v", role, typ)
			}
		}
	}
}

func TestSendDeniedMessageExplainsPrivateFriendship(t *testing.T) {
	if got := SendDeniedMessage(&dto.Access{ConvType: 1, PrivateSendBlocked: true}); got != "你与对方已不是好友，请重新添加好友后再发送" {
		t.Fatal(got)
	}
	for _, a := range []*dto.Access{nil, {ConvType: 2, PrivateSendBlocked: true}, {ConvType: 1}} {
		if got := SendDeniedMessage(a); got != "当前会话不允许发送该消息" {
			t.Fatal(got)
		}
	}
}

func TestPrivateBlacklistBlocksEveryMessageTypeBeforeRoleBypass(t *testing.T) {
	for _, role := range []uint32{0, 1, 2} {
		for _, typ := range []pb.MsgType{pb.MsgType_MSG_TYPE_TEXT, pb.MsgType_MSG_TYPE_IMAGE, pb.MsgType_MSG_TYPE_MERGE_FORWARD} {
			for _, own := range []bool{true, false} {
				access := &dto.Access{ConvType: 1, Role: role, PrivateBlocked: own, PrivateBlockedBy: !own}
				message := "对方拒绝接收你的消息"
				if own {
					message = "你已将对方加入黑名单，无法发送消息"
				}
				if CanSend(access, typ) || SendDeniedMessage(access) != message {
					t.Fatalf("blacklist bypassed for own=%t role=%d type=%v", own, role, typ)
				}
				access.PrivateBlocked, access.PrivateBlockedBy = false, false
				if !CanSend(access, typ) {
					t.Fatal("unblocked private chat cannot send")
				}
			}
		}
	}
	if !CanSend(&dto.Access{ConvType: 2, PrivateBlocked: true, PrivateBlockedBy: true}, pb.MsgType_MSG_TYPE_TEXT) {
		t.Fatal("private blacklist affected group sending")
	}
}

func TestCanForwardRejectsBothForwardedForms(t *testing.T) {
	if !CanForward(&pb.Message{MsgType: pb.MsgType_MSG_TYPE_TEXT}) {
		t.Fatal("ordinary text cannot be forwarded")
	}
	for _, message := range []*pb.Message{
		nil,
		{MsgType: pb.MsgType_MSG_TYPE_MERGE_FORWARD},
		{MsgType: pb.MsgType_MSG_TYPE_TEXT, ForwardParentId: 100},
		{MsgType: pb.MsgType_MSG_TYPE_TEXT, Status: pb.MsgStatus_MSG_STATUS_REVOKED},
		{MsgType: pb.MsgType_MSG_TYPE_OPERATION_TIP},
	} {
		if CanForward(message) {
			t.Fatalf("forbidden source accepted: %v", message)
		}
	}
}

func TestFinancialMessagesCannotBeSentOrForwarded(t *testing.T) {
	for _, typ := range []pb.MsgType{
		pb.MsgType_MSG_TYPE_RED_ENVELOPE,
		pb.MsgType_MSG_TYPE_RED_ENVELOPE_CLAIM,
		pb.MsgType_MSG_TYPE_RED_ENVELOPE_REFUND,
		pb.MsgType_MSG_TYPE_TRANSFER,
		pb.MsgType_MSG_TYPE_TRANSFER_RECEIVED,
		pb.MsgType_MSG_TYPE_TRANSFER_REFUND,
	} {
		t.Run(typ.String(), func(t *testing.T) {
			if _, _, err := Body(typ, `{"event_id":"101"}`); err == nil || err.Error() != "该消息类型不能直接发送" {
				t.Fatalf("financial type passed public send validation: %v", err)
			}
			if CanForward(&pb.Message{MsgType: typ, Status: pb.MsgStatus_MSG_STATUS_NORMAL}) {
				t.Fatal("financial message accepted as a forward source")
			}
		})
	}
}
