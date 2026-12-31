package service

import (
	"crypto/rand"
	"lark/pkg/constant"
	"math"
	"testing"
)

func TestAllocationConservesCentsAtBoundaries(t *testing.T) {
	for _, total := range []uint64{200, 201, 10000, math.MaxInt64} {
		shares, err := allocateShares(1, total, 200, constant.EnvelopeRandom, rand.Reader)
		if err != nil {
			t.Fatal(err)
		}
		var sum uint64
		for i, share := range shares {
			if share.ShareNo != uint32(i+1) || share.Amount == 0 {
				t.Fatal("invalid share")
			}
			sum += share.Amount
		}
		if sum != total {
			t.Fatalf("sum %d total %d", sum, total)
		}
	}
	shares, err := allocateShares(1, 300, 3, constant.EnvelopeEqual, rand.Reader)
	if err != nil || len(shares) != 3 || shares[0].Amount != 100 {
		t.Fatalf("equal allocation: %v %v", shares, err)
	}
	if _, err := allocateShares(1, 301, 3, constant.EnvelopeEqual, rand.Reader); err == nil {
		t.Fatal("unequal ordinary packet accepted")
	}
}
