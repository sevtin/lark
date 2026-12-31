package cache

import (
	"context"
	"errors"
	"reflect"
	"testing"
	"time"

	"github.com/redis/go-redis/v9"

	"lark/pkg/common/xjwt"
	"lark/pkg/common/xredis"
)

// Embed the client contract so any unexpected Redis command fails the test.
type codeScriptClient struct {
	redis.UniversalClient
	wantCtx context.Context
	t       *testing.T
	result  any
	err     error
}

func (f codeScriptClient) EvalSha(ctx context.Context, hash string, keys []string, args ...any) *redis.Cmd {
	f.t.Helper()
	wantKey := "test:user:code:" + xjwt.Hash("86:123:sign_up")
	if ctx != f.wantCtx || hash != consumeCode.Hash() || !reflect.DeepEqual(keys, []string{wantKey}) ||
		!reflect.DeepEqual(args, []any{xjwt.Hash("123456"), userCodeMaxAttempts}) {
		f.t.Fatalf("unexpected verification script call")
	}
	return redis.NewCmdResult(f.result, f.err)
}

func TestConsumeCodeHandlesScriptResult(t *testing.T) {
	failure := errors.New("Redis unavailable")
	for _, tc := range []struct {
		name   string
		result int64
		err    error
		want   error
	}{
		{name: "consumed", result: 1},
		{name: "expired or invalid", want: ErrCode},
		{name: "Redis error", err: failure, want: failure},
	} {
		t.Run(tc.name, func(t *testing.T) {
			raw := codeScriptClient{t: t, wantCtx: t.Context(), result: tc.result, err: tc.err}
			cache := NewUserCodeCache(xredis.WrapClient(raw, "test:"))
			if err := cache.Consume(t.Context(), "86", "123", "sign_up", "123456"); !errors.Is(err, tc.want) {
				t.Fatalf("Consume() = %v, want %v", err, tc.want)
			}
		})
	}
}

func TestVerificationCodeResendAndAttemptBoundaries(t *testing.T) {
	redisCache, ctx := testSocialCache(t)
	cache := NewUserCodeCache(redisCache.client).(*userCodeCache)
	now := int64(1_000_000)
	cache.nowMillis = func() int64 { return now }
	// country, phone, purpose 分别是验证码测试使用的国家区号、手机号和验证码用途。
	const country, phone, purpose = "86", "123", "sign_up"

	if err := cache.Reserve(ctx, country, phone, purpose, "123456"); err != nil {
		t.Fatal(err)
	}
	ttl, err := redisCache.client.Raw().PTTL(ctx, cache.key(country, phone, purpose)).Result()
	if err != nil || ttl <= UserCodeTTL-time.Second || ttl > UserCodeTTL {
		t.Fatalf("verification TTL = %s, error = %v", ttl, err)
	}
	now += UserCodeResendInterval.Milliseconds() - 1
	if err := cache.Reserve(ctx, country, phone, purpose, "654321"); !errors.Is(err, ErrRateLimit) {
		t.Fatalf("before resend boundary: %v", err)
	}
	now++
	if err := cache.Reserve(ctx, country, phone, purpose, "654321"); err != nil {
		t.Fatalf("at resend boundary: %v", err)
	}
	for range userCodeMaxAttempts {
		if err := cache.Consume(ctx, country, phone, purpose, "123456"); !errors.Is(err, ErrCode) {
			t.Fatalf("old code after resend: %v", err)
		}
	}
	if err := cache.Consume(ctx, country, phone, purpose, "654321"); !errors.Is(err, ErrCode) {
		t.Fatalf("correct code after attempt budget: %v", err)
	}
}
