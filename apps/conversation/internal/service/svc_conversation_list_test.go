package service

import (
	"bytes"
	"log/slog"
	"strings"
	"testing"
	"time"

	"lark/pkg/constant"
	pb "lark/pkg/proto/pb_conversation"
)

func TestActivityOrderObservationReportsWorkAndResult(t *testing.T) {
	var output bytes.Buffer
	previous := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&output, &slog.HandlerOptions{Level: slog.LevelDebug})))
	t.Cleanup(func() { slog.SetDefault(previous) })
	logActivityOrder(t.Context(), true, &activityOrderStats{
		candidates: 900, batches: 2, attempts: 3, exceptional: 7, recovered: 4,
		sortTime: 2 * time.Millisecond,
	}, 80, 50, 15*time.Millisecond)
	logListResult(t.Context(), true, 50, 49)
	for _, field := range []string{
		"candidate_ids=900", "scan_batches=2", "scan_attempts=3", "exceptional_previews=7",
		"recovered_previews=4", "sort_duration=2ms", "ordered=80", "page_ids=50", "returned=49",
	} {
		if !strings.Contains(output.String(), field) {
			t.Fatalf("missing %s in observation: %s", field, output.String())
		}
	}
}

func TestListRejectsMalformedCursor(t *testing.T) {
	s := new(conversationService)
	for _, cursor := range []string{"invalid", "short:0", "1:2:3:4"} {
		resp, err := s.List(t.Context(), &pb.ListReq{Uid: 42, Cursor: cursor})
		if err != nil || resp.GetCode() != constant.CONVERSATION_RESULT_CURSOR_INVALID {
			t.Fatalf("cursor %q: %v %v", cursor, resp, err)
		}
	}
}

func TestRecentActivityPageKeepsForwardWatermarkAcrossOlderPages(t *testing.T) {
	order := []conversationOrderEntry{
		{id: 1, lastTime: 0},
		{id: 2, lastTime: 100},
		{id: 3, lastTime: 100},
		{id: 4, lastTime: 200},
	}
	first := recentActivityPage(order, 2, activityCursor{})
	if len(first.IDs) != 2 || first.IDs[0] != 4 || first.IDs[1] != 3 ||
		first.LatestCursor != "200:4" || first.NextCursor != "100:3" || !first.HasMore {
		t.Fatalf("first recent page: %+v", first)
	}
	second := recentActivityPage(order, 2, activityCursor{time: 100, id: 3})
	if len(second.IDs) != 1 || second.IDs[0] != 2 ||
		second.LatestCursor != "200:4" || second.NextCursor != "100:2" || second.HasMore {
		t.Fatalf("older recent page: %+v", second)
	}
	if empty := recentActivityPage(nil, 50, activityCursor{}); empty.LatestCursor != "0:0" || empty.NextCursor != "0:0" || len(empty.IDs) != 0 {
		t.Fatalf("empty recent page: %+v", empty)
	}
}
