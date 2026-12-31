package service

import (
	"testing"

	"google.golang.org/protobuf/proto"

	group "lark/pkg/proto/dto_group"
	dto "lark/pkg/proto/dto_msg"
)

func TestPreviewVersionIgnoresReadsButTracksVisibilityChanges(t *testing.T) {
	v := &conversationSource{
		info: &group.ConversationListInfo{ConvId: 9, ConvType: 2}, settings: &group.ConversationListSettings{},
		head: &dto.CommitPosition{ConvId: 9, MsgSeq: 8, EventSeq: 10},
		read: &dto.ReadPosition{ConvId: 9, StateVer: 3, HasDeletes: true}, epoch: "epoch",
		pointers: []*dto.SummaryPointer{{ConvId: 9, MsgSeq: 8, VisibleFromSeq: 8}},
	}
	before, err := v.projectionFingerprint()
	if err != nil {
		t.Fatal(err)
	}
	fullBefore, _ := v.listFingerprint()
	v.read.ReadSeq, v.read.MsgCount, v.read.StateVer = 8, 4, 4
	after, err := v.projectionFingerprint()
	fullAfter, _ := v.listFingerprint()
	if err != nil || before != after || fullBefore == fullAfter {
		t.Fatalf("read should invalidate details but preserve preview: %v", err)
	}
	for name, change := range map[string]func(*conversationSource){
		"recall, delete or edit": func(v *conversationSource) { v.head.EventSeq++ },
		"clear":                  func(v *conversationSource) { v.settings.ClearSeq++ },
		"join":                   func(v *conversationSource) { v.settings.MinVisibleSeq = 2 },
		"conversation type":      func(v *conversationSource) { v.info.ConvType = 1 },
		"epoch":                  func(v *conversationSource) { v.epoch = "new" },
	} {
		t.Run(name, func(t *testing.T) {
			fresh := *v
			fresh.info = proto.Clone(v.info).(*group.ConversationListInfo)
			fresh.settings = proto.Clone(v.settings).(*group.ConversationListSettings)
			fresh.head = proto.Clone(v.head).(*dto.CommitPosition)
			change(&fresh)
			version, err := fresh.projectionFingerprint()
			if err != nil || version == before {
				t.Fatalf("visibility change did not invalidate preview: %v", err)
			}
		})
	}
}
