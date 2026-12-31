package service

import (
	pb "lark/pkg/proto/pb_red"
	"testing"
)

func TestEnvelopeRequestHashIncludesNormalizedReceiverScope(t *testing.T) {
	req := &pb.SendReq{ConvId: 30, ConvType: 1, Amount: 100, TotalCount: 1, EnvelopeType: 1, ReceiverType: 1}
	original, err := sendHash(req)
	if err != nil {
		t.Fatal(err)
	}
	req.ReceiverUids = []uint64{20}
	changed, err := sendHash(req)
	if err != nil {
		t.Fatal(err)
	}
	if original == changed {
		t.Fatal("changed receiver scope reused original request")
	}
	req.ReceiverUids = []uint64{30, 20, 20}
	first, _ := sendHash(req)
	if req.ReceiverUids[0] != 30 {
		t.Fatal("hash mutated caller input")
	}
	req.ReceiverUids = []uint64{20, 30}
	second, _ := sendHash(req)
	if first != second {
		t.Fatal("semantic receiver set has unstable digest")
	}
}
