package service

import (
	"lark/domain/cache"
	dto "lark/pkg/proto/dto_group"
	msgdto "lark/pkg/proto/dto_msg"
	"testing"
)

func TestProjectionVisibilityPreservesHiddenAndClearBoundaries(t *testing.T) {
	view := &conversationSource{info: &dto.ConversationListInfo{ClearSeq: 4}, settings: &dto.ConversationListSettings{ClearSeq: 6, MinVisibleSeq: 9, DeletedTs: 1, HiddenSeq: 20}, projection: &cache.ConversationProjection{LastSeq: 20}}
	if view.historyLower() != 8 || view.visible() {
		t.Fatalf("old activity exposed: %+v", view)
	}
	view.settings.MinVisibleSeq = 12
	if view.historyLower() != 11 {
		t.Fatal("personal visibility projection ignored")
	}
	view.projection.LastSeq = 21
	if !view.visible() {
		t.Fatal("new activity did not restore hidden conversation")
	}
	access := listMessageAccess{deleted: map[uint64]bool{10: true}, audiences: map[uint64]*msgdto.ListAudience{}}
	if access.visible(&msgdto.ListMessage{MsgSeq: 30, MsgType: 11, RefSeq: 10}, view.historyLower(), 2) {
		t.Fatal("recall of personally deleted message exposed")
	}
	if access.visible(&msgdto.ListMessage{MsgSeq: 30, MsgType: 11, RefSeq: 7}, view.historyLower(), 2) {
		t.Fatal("recall crossed clear boundary")
	}
}

func TestPrivateMessagesIgnoreAudienceRestrictions(t *testing.T) {
	access := listMessageAccess{deleted: map[uint64]bool{}, audiences: map[uint64]*msgdto.ListAudience{}}
	message := &msgdto.ListMessage{MsgSeq: 10, VisibilityScope: 1}
	if !access.visible(message, 0, 1) {
		t.Fatal("private peer message hidden by audience")
	}
	if access.visible(message, 0, 2) {
		t.Fatal("group whitelist bypassed")
	}
	access.deleted[10] = true
	if access.visible(message, 0, 1) {
		t.Fatal("private personal deletion ignored")
	}
}
