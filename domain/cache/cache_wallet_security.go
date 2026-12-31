package cache

import (
	"context"
	"errors"
	"fmt"
	"time"

	"lark/pkg/common/xredis"
)

const (
	PaymentPasswordFailures  = 5
	PaymentPasswordLock      = 15 * time.Minute
	paymentVerificationLease = 10 * time.Second
)

var (
	ErrPaymentPasswordLocked    = errors.New("payment password is locked")
	ErrPaymentVerificationBusy  = errors.New("payment verification is in progress")
	ErrPaymentPasswordIncorrect = errors.New("incorrect payment password")
)

type PaymentGuard interface {
	Begin(ctx context.Context, uid uint64, version uint64, token string) error
	Finish(ctx context.Context, uid uint64, version uint64, token string, correct bool) error
}

type paymentGuard struct{ redis *xredis.Client }

func NewPaymentGuard(redis *xredis.Client) PaymentGuard { return &paymentGuard{redis: redis} }

// 单键脚本使用Redis时钟，凭证版本隔离旧验证结果；同用户同版本只并行一个慢哈希验证。
const paymentGuardBegin = `
local t=redis.call('TIME'); local now=t[1]*1000+math.floor(t[2]/1000)
if tonumber(redis.call('HGET',KEYS[1],'locked') or '0')>now then return 1 end
if tonumber(redis.call('HGET',KEYS[1],'lease') or '0')>now then return 2 end
redis.call('HSET',KEYS[1],'token',ARGV[1],'lease',now+tonumber(ARGV[2]))
redis.call('PEXPIRE',KEYS[1],ARGV[3]); return 0`

const paymentGuardFinish = `
local t=redis.call('TIME'); local now=t[1]*1000+math.floor(t[2]/1000)
if redis.call('HGET',KEYS[1],'token')~=ARGV[1] then return 2 end
if tonumber(redis.call('HGET',KEYS[1],'lease') or '0')<=now then return 2 end
if tonumber(redis.call('HGET',KEYS[1],'locked') or '0')>now then return 1 end
if ARGV[2]=='1' then redis.call('DEL',KEYS[1]); return 0 end
redis.call('HDEL',KEYS[1],'token','lease')
local failures=redis.call('HINCRBY',KEYS[1],'failures',1)
redis.call('PEXPIRE',KEYS[1],ARGV[4])
if failures>=tonumber(ARGV[3]) then redis.call('HSET',KEYS[1],'locked',now+tonumber(ARGV[4])); return 1 end
return 3`

func (g *paymentGuard) Begin(ctx context.Context, uid uint64, version uint64, token string) error {
	key := g.redis.RealKey(fmt.Sprintf("wallet:security:{%d}:%d", uid, version))
	result, err := g.redis.Raw().Eval(ctx, paymentGuardBegin, []string{key}, token, paymentVerificationLease.Milliseconds(), PaymentPasswordLock.Milliseconds()).Int()
	if err != nil {
		return fmt.Errorf("begin payment verification: %w", err)
	}
	if result == 1 {
		return ErrPaymentPasswordLocked
	}
	if result == 2 {
		return ErrPaymentVerificationBusy
	}
	return nil
}

func (g *paymentGuard) Finish(ctx context.Context, uid uint64, version uint64, token string, correct bool) error {
	key := g.redis.RealKey(fmt.Sprintf("wallet:security:{%d}:%d", uid, version))
	valid := "0"
	if correct {
		valid = "1"
	}
	result, err := g.redis.Raw().Eval(ctx, paymentGuardFinish, []string{key}, token, valid, PaymentPasswordFailures, PaymentPasswordLock.Milliseconds()).Int()
	if err != nil {
		return fmt.Errorf("finish payment verification: %w", err)
	}
	switch result {
	case 1:
		return ErrPaymentPasswordLocked
	case 2:
		return ErrPaymentVerificationBusy
	case 3:
		return ErrPaymentPasswordIncorrect
	}
	return nil
}
