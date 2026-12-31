package sociallist

import (
	"math"
	"testing"

	dto "lark/pkg/proto/dto_friend"
)

func TestPageSizesClampUnsignedLimit(t *testing.T) {
	if PageSize(0) != 50 || PageSize(math.MaxUint32) != 200 {
		t.Fatal("ordinary pagination must use its default and cap")
	}
	if SyncPageSize(0) != 50 || SyncPageSize(math.MaxUint32) != 500 {
		t.Fatal("sync pagination must use its default and cap")
	}
}

func TestNeedsReset(t *testing.T) {
	state := &dto.UserListState{StateId: 9, Ver: 20, FloorVer: 5}
	current, stale := uint64(20), uint64(19)
	for _, tc := range []struct {
		name     string
		stateID  uint64
		after    uint64
		full     bool
		expected *uint64
		reset    bool
	}{
		{name: "incremental at floor", stateID: 9, after: 5},
		{name: "full ignores floor", full: true},
		{name: "incremental below floor", stateID: 9, after: 4, reset: true},
		{name: "missing generation", after: 5, reset: true},
		{name: "changed generation", stateID: 8, full: true, reset: true},
		{name: "future cursor", stateID: 9, after: 21, reset: true},
		{name: "current version", stateID: 9, after: 5, expected: &current},
		{name: "changed version", stateID: 9, after: 5, expected: &stale, reset: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := NeedsReset(state, tc.stateID, tc.after, tc.full, tc.expected); got != tc.reset {
				t.Fatalf("NeedsReset() = %t, want %t", got, tc.reset)
			}
		})
	}
}
