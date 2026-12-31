package service

import (
	"context"
	"errors"
	"maps"
	"slices"
	"testing"

	"github.com/bytedance/sonic"
	"google.golang.org/protobuf/proto"

	"lark/apps/history/testutil"
	"lark/domain/po"
	"lark/domain/query"
	"lark/domain/repo"
	group "lark/pkg/proto/dto_group"
	dto "lark/pkg/proto/dto_msg"
	msg "lark/pkg/proto/pb_msg"
)

type testConversations struct{ repo.ConversationRepository }

func (testConversations) Get(context.Context, uint64) (*dto.Access, error) {
	return &dto.Access{ConvId: 9, ConvType: 2, ClearSeq: 2}, nil
}

type testMembers struct {
	repo.ConversationMemberRepository
}

func (testMembers) Get(context.Context, uint64, uint64) (*dto.Access, error) {
	return &dto.Access{MemberClearSeq: 3, MinVisibleSeq: 5}, nil
}

type testUsers struct {
	repo.UserConversationRepository
}

func (testUsers) ListSettings(context.Context, uint64, uint64) (*group.ConversationListSettings, error) {
	return &group.ConversationListSettings{ConvId: 9, Uid: 42, ClearSeq: 3, MinVisibleSeq: 5}, nil
}

type testReaders struct {
	repo.MessageReadStateRepository
}

func (testReaders) ReadSeq(context.Context, uint64, uint64) (uint64, error) { return 5, nil }

type testMessages struct{ repo.MessageRepository }

func (testMessages) Sequences(context.Context, uint64, uint64, bool, uint32) ([]uint64, error) {
	return []uint64{14, 13, 12, 10, 9, 8, 7, 6, 5, 4}, nil
}
func (testMessages) Get(_ context.Context, _ uint64, seq uint64) (*msg.Message, error) {
	m := &msg.Message{ConvId: 9, MsgSeq: seq, SenderUid: 7, UnreadMode: 1}
	if seq == 10 {
		m.VisibilityScope = 1
	}
	if seq == 9 {
		m.SenderUid = 42
	}
	if seq == 8 {
		m.Status = msg.MsgStatus_MSG_STATUS_REVOKED
	}
	if seq == 7 || seq == 12 {
		m.UnreadMode = 2
	}
	if seq == 13 || seq == 14 {
		m.MsgType = msg.MsgType_MSG_TYPE_OPERATION_TIP
		m.RefSeq = seq - 7
		m.UnreadMode = 0
	}
	return m, nil
}

type testDeletes struct {
	repo.MessageUserDeleteRepository
}

func (testDeletes) Exists(_ context.Context, _ uint64, seq uint64, _ uint64) (bool, error) {
	return seq == 6, nil
}

type testRules struct{ repo.MessageUserRuleRepository }

func (testRules) List(_ context.Context, _ uint64, seq uint64) ([]*po.MessageUserRule, error) {
	if seq == 7 {
		return []*po.MessageUserRule{{Uid: 42, IsUnreadTarget: 1}}, nil
	}
	return nil, nil
}
func TestSummaryAppliesHistoryVisibilityAndPreservesMemberCount(t *testing.T) {
	s := &conversationService{conversations: testConversations{}, members: testMembers{}, query: QueryDependencies{Users: testUsers{}, History: testutil.NewMessageQueryClient(t, testutil.MessageQueryDependencies{Previews: testMessages{}, Messages: testMessages{}, Deletes: testDeletes{}, Rules: testRules{}})}}
	info, _ := testConversations{}.ListInfo(t.Context(), 9)
	settings, _ := testUsers{}.ListSettings(t.Context(), 42, 9)
	view := &conversationSource{info: info, settings: settings, head: &dto.CommitPosition{MsgSeq: 14, TotalMsgCount: 4}, read: &dto.ReadPosition{ReadSeq: 5, MsgCount: 3}, pointers: []*dto.SummaryPointer{{MsgSeq: 12, VisibleFromSeq: 12}}, version: "test"}
	counts, err := s.unreadCounts(t.Context(), 42, []*conversationSource{view})
	if err != nil {
		t.Fatal(err)
	}
	candidates, err := s.previewMetadata(t.Context(), 42, []*conversationSource{view})
	if err != nil {
		t.Fatal(err)
	}
	projection, err := s.scanProjection(t.Context(), 42, view, candidates[info.ConvId])
	if err != nil {
		t.Fatal(err)
	}
	view.unread = counts[info.ConvId]
	item := view.listItem(&msg.MessagePreview{MsgSeq: projection.LastSeq})
	// 14 recalls an older message; 13 references a personally deleted message.
	// 12 has no selected target; 10 is private to another audience; 9 is own; 8 recalled; 7 counts;
	// 6 personally deleted; 5 already read; 4 below the effective history boundary.
	if item == nil || item.Last == nil || item.Last.MsgSeq != 12 || item.UnreadCount != 1 {
		t.Fatalf("unexpected summary: %v", item)
	}
}

func TestListItemOmitsOnlySettingsDeletionTime(t *testing.T) {
	info, _ := testConversations{}.ListInfo(t.Context(), 9)
	view := &conversationSource{info: info}
	view.settings = &group.ConversationListSettings{
		Uid: 42, ConvId: 9, ConvType: 2, GroupVer: 11, RemovedTs: 12, Remark: "test",
		Role: 1, MinVisibleSeq: 5, ClearSeq: 1, StateVer: 13, UnreadMark: 1,
		MuteUntilTs: 14, FolderId: 2, PinnedOrder: 3, HiddenSeq: 4, DeletedTs: 15,
	}
	item := view.listItem(nil)
	payload, err := sonic.Marshal(item)
	if err != nil {
		t.Fatal(err)
	}
	var output struct {
		Conversation map[string]any `json:"conversation"`
		Settings     map[string]any `json:"settings"`
	}
	if err := sonic.Unmarshal(payload, &output); err != nil {
		t.Fatal(err)
	}
	for _, field := range []string{"creator_uid", "about", "created_ts", "updated_ts"} {
		if _, exists := output.Conversation[field]; exists {
			t.Fatalf("conversation list still exposes %s: %s", field, payload)
		}
	}
	expected := map[string]any{
		"uid": "42", "conv_id": "9", "conv_type": float64(2), "group_ver": "11",
		"removed_ts": float64(12), "remark": "test", "member_status": float64(0), "role": float64(1),
		"min_visible_seq": "5", "clear_seq": "1", "state_ver": "13", "unread_mark": float64(1),
		"mute_until_ts": float64(14), "folder_id": float64(2), "pinned_order": float64(3), "hidden_seq": "4",
	}
	if !maps.Equal(output.Settings, expected) {
		t.Fatalf("unexpected public settings: %s", payload)
	}
	if output.Conversation["conv_id"] != "9" || output.Conversation["conv_name"] != "test" {
		t.Fatalf("retained list fields changed: %s", payload)
	}
}

func (testConversations) ListInfo(context.Context, uint64) (*group.ConversationListInfo, error) {
	return &group.ConversationListInfo{ConvId: 9, ConvType: 2, ConvName: "test"}, nil
}

func (testMessages) ListMetadata(context.Context, uint64, uint64, uint64, uint64, int) ([]*dto.ListMessage, error) {
	return nil, errors.New("valid preview pointer should not scan history")
}
func (m testMessages) FindListMetadata(ctx context.Context, id uint64, seqs []uint64) ([]*dto.ListMessage, error) {
	rows := []*dto.ListMessage{}
	for _, seq := range []uint64{14, 13, 12, 10, 9, 8, 7, 6, 5, 4} {
		if !slices.Contains(seqs, seq) {
			continue
		}
		message, _ := m.Get(ctx, id, seq)
		rows = append(rows, &dto.ListMessage{MsgSeq: seq, SenderUid: message.SenderUid, UnreadMode: message.UnreadMode, VisibilityScope: message.VisibilityScope, Status: uint32(message.Status), MsgType: uint32(message.MsgType), RefSeq: message.RefSeq})
	}
	return rows, nil
}
func (testDeletes) FindDeleted(context.Context, uint64, uint64, []uint64) ([]uint64, error) {
	return []uint64{6}, nil
}
func (testRules) FindAudience(context.Context, uint64, uint64, []uint64) ([]*dto.ListAudience, error) {
	return []*dto.ListAudience{{MsgSeq: 7, IsUnreadTarget: 1}}, nil
}

func (m testMessages) Candidates(ctx context.Context, _ uint64, positions []*dto.MessagePosition) ([]*query.PreviewCandidate, error) {
	var out []*query.PreviewCandidate
	for _, position := range positions {
		rows, err := m.FindListMetadata(ctx, position.ConvId, []uint64{position.MsgSeq})
		if err != nil {
			return nil, err
		}
		for _, row := range rows {
			row.ConvId = position.ConvId
			candidate := &query.PreviewCandidate{Deleted: row.MsgSeq == 6, RefDeleted: row.RefSeq == 6}
			proto.Merge(&candidate.Message, row)
			out = append(out, candidate)
		}
	}
	return out, nil
}

func TestListPreviewJSONPreservesSenderAndChangeSequence(t *testing.T) {
	view := &conversationSource{
		info:     &group.ConversationListInfo{ConvId: 9},
		settings: &group.ConversationListSettings{ConvId: 9},
	}
	item := view.listItem(&msg.MessagePreview{
		ConvId: 9, MsgSeq: 6, MsgType: msg.MsgType_MSG_TYPE_TEXT,
		Body: []byte("preview"), SrvTs: 1234, Source: msg.MsgSource_MSG_SOURCE_USER,
		SenderUid: 9007199254740993, SenderName: "发送者", SenderAvatar: "avatar.png",
		ChangeSeq: 9007199254740995,
	})
	payload, err := sonic.Marshal(item)
	if err != nil {
		t.Fatal(err)
	}
	var output struct {
		Last map[string]any `json:"last"`
	}
	if err := sonic.Unmarshal(payload, &output); err != nil {
		t.Fatal(err)
	}
	expected := map[string]any{
		"conv_id": "9", "msg_seq": "6", "msg_type": float64(1), "body": "cHJldmlldw==",
		"status": float64(0), "srv_ts": float64(1234), "source": float64(1),
		"sender_uid": "9007199254740993", "sender_name": "发送者", "sender_avatar": "avatar.png",
		"change_seq": "9007199254740995",
	}
	if !maps.Equal(output.Last, expected) {
		t.Fatalf("unexpected preview JSON: %s", payload)
	}
}
