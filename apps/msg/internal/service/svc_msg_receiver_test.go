package service

import (
	dto "lark/pkg/proto/dto_msg"
	"testing"
)

func TestPrivateReceiverUsesTrustedConversationPair(t *testing.T) {
	for _, test := range []struct {
		kind                 uint32
		low, high, uid, want uint64
	}{{1, 10, 20, 10, 20}, {1, 10, 20, 20, 10}, {1, 10, 10, 10, 10}, {2, 0, 0, 10, 0}} {
		actual := privateReceiver(&dto.Access{ConvType: test.kind, PrivateUidLow: test.low, PrivateUidHigh: test.high}, test.uid)
		if actual != test.want {
			t.Fatalf("receiver=%d want=%d", actual, test.want)
		}
	}
}
