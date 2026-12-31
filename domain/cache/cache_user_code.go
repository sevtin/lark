package cache

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/redis/go-redis/v9"

	"lark/pkg/common/xjwt"
	"lark/pkg/common/xredis"
	"lark/pkg/utils"
)

var (
	ErrCode      = errors.New("invalid or expired verification code")
	ErrRateLimit = errors.New("too many requests; try again later")
)

type UserCodeCache interface {
	Reserve(ctx context.Context, country string, phone string, purpose string, code string) error
	Consume(ctx context.Context, country string, phone string, purpose string, code string) error
	Cancel(ctx context.Context, country string, phone string, purpose string, code string) error
	Allow(ctx context.Context, key string, limit int64, ttl time.Duration) error
}

const (
	// UserCodeTTL 是已签发验证码的有效期。
	UserCodeTTL = 5 * time.Minute
	// UserCodeResendInterval 是同一账号和用途两次验证码签发之间的最短间隔。
	UserCodeResendInterval = time.Minute
	// userCodeMaxAttempts 限制单个验证码允许的验证尝试次数。
	userCodeMaxAttempts = 5
)

type userCodeCache struct {
	client    *xredis.Client
	nowMillis func() int64
}

func NewUserCodeCache(client *xredis.Client) UserCodeCache {
	return &userCodeCache{client: client, nowMillis: utils.NowMillis}
}

func (c *userCodeCache) key(country, phone, purpose string) string {
	return c.client.RealKey("user:code:" + xjwt.Hash(country+":"+phone+":"+purpose))
}

var reserveCode = redis.NewScript(`
local sent=redis.call('HGET',KEYS[1],'sent')
if sent and tonumber(ARGV[2])-tonumber(sent)<tonumber(ARGV[3]) then return 0 end
redis.call('HSET',KEYS[1],'hash',ARGV[1],'sent',ARGV[2],'attempts',0)
redis.call('PEXPIRE',KEYS[1],ARGV[4])
return 1`)

func (c *userCodeCache) Reserve(ctx context.Context, country, phone, purpose, code string) error {
	n, err := reserveCode.Run(ctx, c.client.Raw(), []string{c.key(country, phone, purpose)}, xjwt.Hash(code), c.nowMillis(), UserCodeResendInterval.Milliseconds(), UserCodeTTL.Milliseconds()).Int()
	if err != nil {
		return err
	}
	if n != 1 {
		return ErrRateLimit
	}
	return nil
}

var consumeCode = redis.NewScript(`
local hash=redis.call('HGET',KEYS[1],'hash')
if not hash then return 0 end
local attempts=redis.call('HINCRBY',KEYS[1],'attempts',1)
if attempts>tonumber(ARGV[2]) then return 0 end
if hash~=ARGV[1] then return 0 end
redis.call('HDEL',KEYS[1],'hash')
return 1`)

func (c *userCodeCache) Consume(ctx context.Context, country, phone, purpose, code string) error {
	n, err := consumeCode.Run(ctx, c.client.Raw(), []string{c.key(country, phone, purpose)}, xjwt.Hash(code), userCodeMaxAttempts).Int()
	if err != nil {
		return err
	}
	if n != 1 {
		return ErrCode
	}
	return nil
}

var cancelCode = redis.NewScript(`if redis.call('HGET',KEYS[1],'hash')==ARGV[1] then return redis.call('DEL',KEYS[1]) end return 0`)

func (c *userCodeCache) Cancel(ctx context.Context, country, phone, purpose, code string) error {
	return cancelCode.Run(ctx, c.client.Raw(), []string{c.key(country, phone, purpose)}, xjwt.Hash(code)).Err()
}

var allowCode = redis.NewScript(`local n=redis.call('INCR',KEYS[1]); if n==1 then redis.call('PEXPIRE',KEYS[1],ARGV[1]) end; return n`)

func (c *userCodeCache) Allow(ctx context.Context, key string, limit int64, ttl time.Duration) error {
	n, err := allowCode.Run(ctx, c.client.Raw(), []string{c.client.RealKey("user:rate:" + xjwt.Hash(key))}, ttl.Milliseconds()).Int64()
	if err != nil {
		return fmt.Errorf("rate limit: %w", err)
	}
	if n > limit {
		return ErrRateLimit
	}
	return nil
}
