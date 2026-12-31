package cache

import (
	"bytes"
	"errors"
	"io"
	"testing"
	"testing/iotest"
	"time"

	dto "lark/pkg/proto/dto_red"
)

// 故障只注入独立Redis进程，不访问开发实例。
func TestEnvelopeCorruptionDoesNotPartiallyReserve(t *testing.T) {
	for _, broken := range []string{"deadline_type", "malformed_share", "malformed_reservation"} {
		t.Run(broken, func(t *testing.T) {
			fixture, ctx := testSocialCache(t)
			c := NewEnvelopeClaims(fixture.client).(*envelopeClaims)
			now := uint64(time.Now().UnixMilli())
			shares := []*dto.RedEnvelopeShareState{{EnvelopeId: 1, ShareNo: 1, Amount: 500}}
			if err := c.Build(ctx, 1, now+60000, now, shares); err != nil {
				t.Fatal(err)
			}
			generation := c.redis.Raw().HGet(ctx, c.keys(1, "")[0], "generation").Val()
			keys := c.keys(1, generation)
			switch broken {
			case "deadline_type":
				if err := c.redis.Raw().Set(ctx, keys[3], "wrong-type", 0).Err(); err != nil {
					t.Fatal(err)
				}
			case "malformed_share":
				if err := c.redis.Raw().LSet(ctx, keys[1], 0, "broken").Err(); err != nil {
					t.Fatal(err)
				}
			case "malformed_reservation":
				if _, err := c.Reserve(ctx, 1, 2, now); err != nil {
					t.Fatal(err)
				}
				if err := c.redis.Raw().HSet(ctx, keys[2], "2", "broken").Err(); err != nil {
					t.Fatal(err)
				}
			}
			beforeList := c.redis.Raw().LRange(ctx, keys[1], 0, -1).Val()
			beforeHash := c.redis.Raw().HGetAll(ctx, keys[2]).Val()
			if _, err := c.Reserve(ctx, 1, 3, now); !errors.Is(err, ErrEnvelopeNotReady) {
				t.Fatalf("corrupt cache must request rebuild: %v", err)
			}
			if got := c.redis.Raw().LLen(ctx, keys[1]).Val(); got != int64(len(beforeList)) {
				t.Fatal("candidate removed before validation")
			}
			if got := c.redis.Raw().HLen(ctx, keys[2]).Val(); got != int64(len(beforeHash)) {
				t.Fatal("reservation partially written")
			}
			state, err := c.State(ctx, 1)
			if err != nil || state.Ready {
				t.Fatalf("corruption accepted: %+v %v", state, err)
			}
			if err := c.Build(ctx, 1, now+60000, now, shares); err != nil {
				t.Fatal(err)
			}
			r, err := c.Reserve(ctx, 1, 3, now)
			if err != nil || r.Amount != 500 {
				t.Fatalf("rebuild failed: %+v %v", r, err)
			}
		})
	}
}

func TestEnvelopeReleaseValidatesBeforeRemovingReservation(t *testing.T) {
	fixture, ctx := testSocialCache(t)
	c := NewEnvelopeClaims(fixture.client).(*envelopeClaims)
	now := uint64(time.Now().UnixMilli())
	if err := c.Build(ctx, 1, now+60000, now, []*dto.RedEnvelopeShareState{{EnvelopeId: 1, ShareNo: 1, Amount: 500}}); err != nil {
		t.Fatal(err)
	}
	r, err := c.Reserve(ctx, 1, 2, now)
	if err != nil {
		t.Fatal(err)
	}
	keys := c.keys(1, r.Generation)
	if err := c.redis.Raw().Set(ctx, keys[1], "wrong-type", 0).Err(); err != nil {
		t.Fatal(err)
	}
	if err := c.Release(ctx, r, true, now); !errors.Is(err, ErrEnvelopeNotReady) {
		t.Fatalf("expected corruption: %v", err)
	}
	if c.redis.Raw().HLen(ctx, keys[2]).Val() != 1 || c.redis.Raw().ZCard(ctx, keys[3]).Val() != 1 {
		t.Fatal("release partially removed reservation")
	}
}

func TestEnvelopeReservationLifecycleAndGenerationFence(t *testing.T) {
	fixture, ctx := testSocialCache(t)
	c := NewEnvelopeClaims(fixture.client).(*envelopeClaims)
	now := uint64(time.Now().UnixMilli())
	// 大于Lua安全整数范围的金额必须保持十进制字符串精度。
	const amount uint64 = 9007199254740993
	shares := []*dto.RedEnvelopeShareState{{EnvelopeId: 1, ShareNo: 1, Amount: amount}}
	if err := c.Build(ctx, 1, now+60000, now, shares); err != nil {
		t.Fatal(err)
	}
	first, err := c.Reserve(ctx, 1, 2, now)
	if err != nil || first.Amount != amount {
		t.Fatalf("reserve amount: %v %v", first, err)
	}
	state, err := c.State(ctx, 1)
	if err != nil || !state.Ready || state.Available != 0 || state.Reserved != 1 {
		t.Fatalf("state: %v %v", state, err)
	}
	retry, err := c.Reserve(ctx, 1, 2, now)
	if err != nil || *retry != *first {
		t.Fatalf("same user must reuse token: %v %v", retry, err)
	}
	if err := c.Release(ctx, first, true, now); err != nil {
		t.Fatal(err)
	}
	next, err := c.Reserve(ctx, 1, 2, now)
	if err != nil || next.Token == first.Token {
		t.Fatalf("new reservation: %v %v", next, err)
	}
	if err := c.Confirm(ctx, first); err != nil {
		t.Fatal(err)
	}
	state, err = c.State(ctx, 1)
	if err != nil || state.Reserved != 1 {
		t.Fatalf("stale token removed new reservation: %v %v", state, err)
	}
	if err := c.Build(ctx, 1, now+60000, now, shares); err != nil {
		t.Fatal(err)
	}
	if err := c.Confirm(ctx, next); err != nil {
		t.Fatal(err)
	}
	state, err = c.State(ctx, 1)
	if err != nil || !state.Ready || state.Available != 1 || state.Reserved != 0 {
		t.Fatalf("stale generation changed new cache: %v %v", state, err)
	}
}

func TestEnvelopeTokenReader(t *testing.T) {
	c := &envelopeClaims{random: iotest.OneByteReader(bytes.NewReader(bytes.Repeat([]byte{0xab}, envelopeTokenBytes)))}
	token, err := c.token()
	if err != nil || token != "abababababababababababababababab" {
		t.Fatalf("short reads must produce a complete token: %q %v", token, err)
	}
	c.random = bytes.NewReader([]byte{0xab})
	if _, err := c.token(); !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Fatalf("partial randomness must fail: %v", err)
	}
	failure := errors.New("random source unavailable")
	c.random = iotest.ErrReader(failure)
	if _, err := c.token(); !errors.Is(err, failure) {
		t.Fatalf("random source error must be preserved: %v", err)
	}
}

func TestEnvelopeRandomFailurePreservesCandidates(t *testing.T) {
	fixture, ctx := testSocialCache(t)
	c := NewEnvelopeClaims(fixture.client).(*envelopeClaims)
	now := uint64(time.Now().UnixMilli())
	shares := []*dto.RedEnvelopeShareState{{EnvelopeId: 1, ShareNo: 1, Amount: 500}}
	failure := errors.New("random source unavailable")
	c.random = iotest.ErrReader(failure)
	if err := c.Build(ctx, 1, now+60000, now, shares); !errors.Is(err, failure) {
		t.Fatalf("build must preserve random source failure: %v", err)
	}
	state, err := c.State(ctx, 1)
	if err != nil || state.Ready {
		t.Fatalf("failed build must not publish a generation: %+v %v", state, err)
	}
	c.random = bytes.NewReader(bytes.Repeat([]byte{0xab}, envelopeTokenBytes))
	if err := c.Build(ctx, 1, now+60000, now, shares); err != nil {
		t.Fatal(err)
	}
	c.random = iotest.ErrReader(failure)
	if _, err := c.Reserve(ctx, 1, 2, now); !errors.Is(err, failure) {
		t.Fatalf("reserve must preserve random source failure: %v", err)
	}
	state, err = c.State(ctx, 1)
	if err != nil || !state.Ready || state.Available != 1 || state.Reserved != 0 {
		t.Fatalf("failed reservation changed candidates: %+v %v", state, err)
	}
}
