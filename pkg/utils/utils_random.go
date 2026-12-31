// Copyright (c) 2015-present Mattermost, Inc. All Rights Reserved.
// See LICENSE.txt for license information.

package utils

import (
	"math/rand/v2"
)

type Range struct {
	Begin int
	End   int
}

func RandomInt(r Range) int {
	if r.End <= r.Begin {
		return r.Begin
	}
	// Unsigned arithmetic also covers ranges spanning the entire int domain.
	width := uint64(uint(r.End)-uint(r.Begin)) + 1
	if width == 0 {
		return int(rand.Uint64())
	}
	return int(uint(r.Begin) + uint(rand.Uint64N(width)))
}

// RandomRedEnvelope returns the amount of one share in the input currency unit.
func RandomRedEnvelope(amount, num int) int {
	return randomRedEnvelope(amount, num, rand.IntN)
}

func randomRedEnvelope(amount, num int, draw func(int) int) int {
	const minimumShare = 1
	if amount <= 0 || num <= 0 {
		return 0
	}
	if num == 1 {
		return amount
	}
	if amount < num {
		return 0
	}
	return draw(amount/num) + minimumShare
}
