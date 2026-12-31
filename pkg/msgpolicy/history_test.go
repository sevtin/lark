package msgpolicy

import (
	"testing"

	"lark/pkg/constant"
	dto "lark/pkg/proto/dto_msg"
	msg "lark/pkg/proto/pb_msg"
)

func TestRecallHistoryVisibility(t *testing.T) {
	row := &dto.ListMessage{
		MsgSeq: 120, MsgType: uint32(msg.MsgType_MSG_TYPE_OPERATION_TIP),
		RefSeq: 90, VisibilityScope: VisibilitySelectedMembers,
	}
	for _, tc := range []struct {
		name       string
		lower      uint64
		deleted    map[uint64]bool
		inAudience bool
		want       HistoryVisibility
	}{
		{name: "original cleared", lower: 90, inAudience: true, want: HistoryOutsideRange},
		{name: "original deleted before audience check", deleted: map[uint64]bool{90: true}, want: HistoryDeleted},
		{name: "notice deleted", deleted: map[uint64]bool{120: true}, inAudience: true, want: HistoryDeleted},
		{name: "missing audience", want: HistoryOutsideAudience},
		{name: "authorized", lower: 89, inAudience: true, want: HistoryVisible},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := CheckHistoryVisibility(row, tc.lower, constant.ConversationTypeGroup, tc.deleted, tc.inAudience); got != tc.want {
				t.Fatalf("visibility=%d want %d", got, tc.want)
			}
		})
	}
	if got := CheckHistoryVisibility(row, 89, constant.ConversationTypePrivate, nil, false); got != HistoryVisible {
		t.Fatalf("private conversation required audience: %d", got)
	}
}
