package service

import (
	"context"
	"strings"
	"testing"

	"gorm.io/gorm"
	"lark/apps/internal/convaccess"
	"lark/domain/cache"
	"lark/domain/repo"
	"lark/pkg/constant"
	dto "lark/pkg/proto/dto_msg"
	pb "lark/pkg/proto/pb_msg"
)

func TestForwardMessagesUseServerSnapshotAndStripIndividualMentionTargets(t *testing.T) {
	messages := []*pb.Message{{SrvMsgId: 4, MsgType: pb.MsgType_MSG_TYPE_MENTION_TEXT, Body: []byte(`{"content":"@所有人 hello","mentions":[{"uid":"0","display_name":"所有人","offset":0,"length":4}]}`)}}
	sources, err := prepareForwardMessages(pb.ForwardMode_FORWARD_MODE_INDIVIDUAL, messages)
	if err != nil || len(sources) != 1 || sources[0].MsgType != pb.MsgType_MSG_TYPE_TEXT || string(sources[0].Body) != `{"content":"@所有人 hello"}` {
		t.Fatalf("individual snapshot: %v %v", sources, err)
	}
	sources, err = prepareForwardMessages(pb.ForwardMode_FORWARD_MODE_MERGED, messages)
	if err != nil || sources[0].MsgType != pb.MsgType_MSG_TYPE_MENTION_TEXT || string(sources[0].Body) != string(messages[0].Body) {
		t.Fatalf("merged snapshot: %v %v", sources, err)
	}
	if messages[0].MsgType != pb.MsgType_MSG_TYPE_MENTION_TEXT {
		t.Fatal("normalization mutated source message")
	}
}
func TestForwardMessagesRejectDuplicatesAndOversizedSnapshots(t *testing.T) {
	message := &pb.Message{SrvMsgId: 4, MsgType: pb.MsgType_MSG_TYPE_TEXT, Body: []byte(strings.Repeat("x", maxForwardSourceBytes+1))}
	if _, err := prepareForwardMessages(pb.ForwardMode_FORWARD_MODE_INDIVIDUAL, []*pb.Message{message}); err == nil {
		t.Fatal("oversized snapshot accepted")
	}
	if _, err := prepareForwardMessages(pb.ForwardMode_FORWARD_MODE_MERGED, []*pb.Message{message, message}); err == nil {
		t.Fatal("duplicate source accepted")
	}
}

func TestForwardDisplayPreservesOriginalSenderAvatarTimeWithoutPrivateRemark(t *testing.T) {
	service := &msgService{users: senderClient{}}
	source := &pb.Message{ConvType: 1, SenderUid: 42, SenderName: "私有备注", SenderAvatar: "original-avatar", SrvTs: 123456, ReplySeq: 4, ReceiverUid: 99}
	message, err := service.forwardDisplay(t.Context(), source)
	if err != nil || message.SenderName != "昵称" || message.SenderUid != 42 || message.SenderAvatar != "original-avatar" || message.SrvTs != 123456 || message.ReplySeq != 0 || message.ReceiverUid != 0 {
		t.Fatalf("forward identity snapshot: %v %v", message, err)
	}
	if source.SenderName != "私有备注" || source.ReplySeq != 4 {
		t.Fatal("source snapshot was mutated")
	}
}

type forwardPositions struct{ repo.MessageRepository }

func (forwardPositions) ForwardPosition(_ context.Context, convID uint64, srvID uint64) (*dto.ForwardPosition, error) {
	if convID != 9 || srvID != 100 {
		return nil, gorm.ErrRecordNotFound
	}
	return &dto.ForwardPosition{ConvId: 9, ConvType: 2, MsgSeq: 3, SrvMsgId: 100}, nil
}

type forwardBodies struct {
	cache.MessageCache
	message *pb.Message
}

func (c forwardBodies) Get(_ context.Context, convID uint64, seq uint64) (*pb.Message, error) {
	if convID != 9 || seq != 3 {
		return nil, gorm.ErrRecordNotFound
	}
	return c.message, nil
}
func TestForwardSourceIDLookupAndReforwardRejection(t *testing.T) {
	for _, mode := range []string{"original", "forwarded-copy", "merged", "denied", "wrong-conversation"} {
		m := &pb.Message{ConvId: 9, ConvType: 2, MsgSeq: 3, SrvMsgId: 100, MsgType: pb.MsgType_MSG_TYPE_TEXT, SenderUid: 42, SenderName: "original", Body: []byte(`{"content":"source"}`)}
		if mode == "forwarded-copy" {
			m.ForwardParentId = 99
		}
		if mode == "merged" {
			m.MsgType = pb.MsgType_MSG_TYPE_MERGE_FORWARD
		}
		service := &msgService{users: senderClient{}, reader: &messageReader{repository: forwardPositions{}, messages: forwardBodies{message: m}, deletes: recallDeleteStub{}, routing: convaccess.New(nil, accessClient{deny: mode == "denied"})}}
		item := &pb.ForwardItem{ConvId: 9, SrvMsgId: 100}
		if mode == "wrong-conversation" {
			item.ConvId = 8
		}
		messages, code, _, err := service.resolveForwardItems(t.Context(), 42, []*pb.ForwardItem{item})
		if err != nil {
			t.Fatal(err)
		}
		if mode == "original" {
			if code != 0 || len(messages) != 1 || messages[0].MsgSeq != 3 {
				t.Fatalf("source position not resolved: %v %d", messages, code)
			}
		} else if code == 0 {
			t.Fatalf("forbidden source %s accepted", mode)
		}
		if mode == "wrong-conversation" && code != constant.MSG_RESULT_NOT_FOUND {
			t.Fatalf("wrong conversation code=%d", code)
		}
	}
}
