package cache

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"
	"time"

	"github.com/go-redsync/redsync/v4"
	"github.com/redis/go-redis/v9"
	"lark/pkg/common/xredis"
	dto "lark/pkg/proto/dto_red"
)

const (
	envelopeReservationLease = 30 * time.Second
	envelopeCacheGrace       = time.Hour
	envelopeBuildLease       = 10 * time.Second
	envelopeCacheMaxShares   = 200
	envelopeTokenBytes       = 16
)

var (
	ErrEnvelopeNotReady          = errors.New("envelope cache not ready")
	ErrEnvelopeExpired           = errors.New("envelope cache deadline reached; verify authoritative state")
	ErrEnvelopeCandidatesPending = errors.New("envelope candidates pending settlement")
)

type EnvelopeReservation struct {
	EnvelopeID uint64
	UID        uint64
	Generation string
	Token      string
	ShareNo    uint32
	Amount     uint64
}
type EnvelopeCacheState struct {
	Ready     bool
	Available int64
	Reserved  int64
	Expires   uint64
}
type EnvelopeClaims interface {
	Build(ctx context.Context, envelopeID uint64, expires uint64, dbNow uint64, shares []*dto.RedEnvelopeShareState) error
	Reserve(ctx context.Context, envelopeID uint64, uid uint64, dbNow uint64) (*EnvelopeReservation, error)
	Confirm(ctx context.Context, reservation *EnvelopeReservation) error
	Release(ctx context.Context, reservation *EnvelopeReservation, requeue bool, dbNow uint64) error
	Expired(ctx context.Context, envelopeID uint64, limit int) ([]*EnvelopeReservation, error)
	State(ctx context.Context, envelopeID uint64) (*EnvelopeCacheState, error)
}
type envelopeClaims struct {
	redis  *xredis.Client
	random io.Reader
}

func NewEnvelopeClaims(redis *xredis.Client) EnvelopeClaims {
	return &envelopeClaims{redis: redis, random: rand.Reader}
}
func envelopeBase(id uint64) string { return fmt.Sprintf("red:{envelope:%d}", id) }
func (c *envelopeClaims) keys(id uint64, generation string) []string {
	base := envelopeBase(id)
	return []string{c.redis.RealKey(base + ":state"), c.redis.RealKey(base + ":" + generation + ":shares"), c.redis.RealKey(base + ":" + generation + ":reservations"), c.redis.RealKey(base + ":" + generation + ":reservation_deadlines")}
}
func (c *envelopeClaims) token() (string, error) {
	var value [envelopeTokenBytes]byte
	if _, err := io.ReadFull(c.random, value[:]); err != nil {
		return "", fmt.Errorf("generate envelope cache token: %w", err)
	}
	return hex.EncodeToString(value[:]), nil
}

const envelopeBuildScript = `
if redis.call('GET',KEYS[3])~=ARGV[1] then return 0 end
local count=tonumber(ARGV[5]); local ttl=tonumber(ARGV[4])
if count<0 or count>200 or ttl<=0 or #ARGV~=5+count then return redis.error_reply('invalid envelope build') end
redis.call('DEL',KEYS[1],KEYS[2])
for i=1,count do redis.call('RPUSH',KEYS[2],ARGV[5+i]) end
if count>0 then redis.call('PEXPIRE',KEYS[2],ttl) end
redis.call('HSET',KEYS[1],'generation',ARGV[2],'expires',ARGV[3],'ready','1')
redis.call('PEXPIRE',KEYS[1],ttl)
return 1`

func (c *envelopeClaims) Build(ctx context.Context, id uint64, expires uint64, dbNow uint64, shares []*dto.RedEnvelopeShareState) error {
	if expires <= dbNow {
		return ErrEnvelopeExpired
	}
	if len(shares) > envelopeCacheMaxShares {
		return errors.New("envelope shares exceed bounded cache size")
	}
	base := envelopeBase(id)
	mutex := c.redis.NewMutex(base+":build_lock", redsync.WithExpiry(envelopeBuildLease), redsync.WithTries(1))
	if err := mutex.LockContext(ctx); err != nil {
		var taken *redsync.ErrTaken
		if errors.As(err, &taken) {
			return ErrEnvelopeNotReady
		}
		return fmt.Errorf("lock envelope cache build: %w", err)
	}
	defer func() {
		cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), time.Second)
		defer cancel()
		_, _ = mutex.UnlockContext(cleanup)
	}()
	generation, err := c.token()
	if err != nil {
		return err
	}
	keys := c.keys(id, generation)
	ttl := expires - dbNow + uint64(envelopeCacheGrace.Milliseconds())
	args := []any{mutex.Value(), generation, strconv.FormatUint(expires, 10), ttl, len(shares)}
	for _, share := range shares {
		if share == nil || share.EnvelopeId != id || share.ShareNo == 0 || share.Amount == 0 {
			return errors.New("invalid persisted envelope share")
		}
		args = append(args, strconv.FormatUint(uint64(share.ShareNo), 10)+":"+strconv.FormatUint(share.Amount, 10))
	}
	result, err := c.redis.Raw().Eval(ctx, envelopeBuildScript, []string{keys[0], keys[1], c.redis.RealKey(base + ":build_lock")}, args...).Int()
	if err != nil {
		return fmt.Errorf("publish envelope cache generation: %w", err)
	}
	if result != 1 {
		return ErrEnvelopeNotReady
	}
	return nil
}

// 所有会修改候选的脚本先校验完整结构。Redis Lua运行错误不会撤销已写入的数据。
// 金额与ID按十进制字符串校验，不能用Lua浮点数验证uint64。
const envelopeCacheValidationScript = `
local function keytype(key, expected)
 local t=redis.call('TYPE',key).ok
 return t=='none' or t==expected
end
local function positive(value, maximum)
 return value and string.match(value,'^[1-9][0-9]*$') and
  (#value<#maximum or (#value==#maximum and value<=maximum))
end
local function candidate(value)
 local share,amount=string.match(value,'^([0-9]+):([0-9]+)$')
 return positive(share,'4294967295') and positive(amount,'9223372036854775807')
end
local function valid()
 if not keytype(KEYS[1],'hash') or not keytype(KEYS[2],'list') or
    not keytype(KEYS[3],'hash') or not keytype(KEYS[4],'zset') then return false end
 local available=redis.call('LLEN',KEYS[2]);local reserved=redis.call('HLEN',KEYS[3])
 if available+reserved>200 or redis.call('ZCARD',KEYS[4])~=reserved then return false end
 for _,value in ipairs(redis.call('LRANGE',KEYS[2],0,-1)) do
  if not candidate(value) then return false end
 end
 local entries=redis.call('HGETALL',KEYS[3])
 for i=1,#entries,2 do
  local uid=entries[i];local value=entries[i+1]
  local token,share=string.match(value,'^([a-f0-9]+):(.+)$')
  if not positive(uid,'9223372036854775807') or not token or #token~=32 or
     not candidate(share) or not redis.call('ZSCORE',KEYS[4],uid) then return false end
 end
 return positive(redis.call('HGET',KEYS[1],'expires'),'9223372036854775807')
end
`

const envelopeGenerationScript = `
if redis.call('TYPE',KEYS[1]).ok~='hash' then return '' end
return redis.call('HGET',KEYS[1],'generation') or ''`

func (c *envelopeClaims) generation(ctx context.Context, id uint64) (string, error) {
	return c.redis.Raw().Eval(ctx, envelopeGenerationScript, []string{c.keys(id, "")[0]}).Text()
}

const envelopeReserveScript = envelopeCacheValidationScript + `
if not keytype(KEYS[1],'hash') then return {'not_ready'} end
if redis.call('HGET',KEYS[1],'generation')~=ARGV[1] or redis.call('HGET',KEYS[1],'ready')~='1' then return {'not_ready'} end
if not valid() then redis.call('HSET',KEYS[1],'ready','0');return {'not_ready'} end
local expires=tonumber(redis.call('HGET',KEYS[1],'expires') or '0')
if tonumber(ARGV[3])>=expires then return {'expired'} end
local ttl=redis.call('PTTL',KEYS[1]); if ttl<=0 then return {'not_ready'} end
local old=redis.call('HGET',KEYS[3],ARGV[2]); if old then return {'ok',old} end
local candidate=redis.call('LPOP',KEYS[2]); if not candidate then return {'pending'} end
local value=ARGV[4]..':'..candidate
redis.call('HSET',KEYS[3],ARGV[2],value)
local t=redis.call('TIME');local now=t[1]*1000+math.floor(t[2]/1000)
redis.call('ZADD',KEYS[4],now+tonumber(ARGV[5]),ARGV[2])
redis.call('PEXPIRE',KEYS[3],ttl);redis.call('PEXPIRE',KEYS[4],ttl)
return {'ok',value}`

func (c *envelopeClaims) Reserve(ctx context.Context, id uint64, uid uint64, dbNow uint64) (*EnvelopeReservation, error) {
	generation, err := c.generation(ctx, id)
	if errors.Is(err, redis.Nil) || (err == nil && generation == "") {
		return nil, ErrEnvelopeNotReady
	}
	if err != nil {
		return nil, fmt.Errorf("read envelope cache generation: %w", err)
	}
	token, err := c.token()
	if err != nil {
		return nil, err
	}
	values, err := c.redis.Raw().Eval(ctx, envelopeReserveScript, c.keys(id, generation), generation, strconv.FormatUint(uid, 10), strconv.FormatUint(dbNow, 10), token, envelopeReservationLease.Milliseconds()).StringSlice()
	if err != nil {
		return nil, fmt.Errorf("reserve envelope candidate: %w", err)
	}
	if len(values) == 0 {
		return nil, errors.New("empty envelope reservation response")
	}
	switch values[0] {
	case "not_ready":
		return nil, ErrEnvelopeNotReady
	case "expired":
		return nil, ErrEnvelopeExpired
	case "pending":
		return nil, ErrEnvelopeCandidatesPending
	case "ok":
		if len(values) != 2 {
			return nil, errors.New("invalid envelope reservation response")
		}
		return decodeReservation(id, uid, generation, values[1])
	}
	return nil, errors.New("unknown envelope reservation status")
}
func decodeReservation(id uint64, uid uint64, generation string, value string) (*EnvelopeReservation, error) {
	parts := strings.Split(value, ":")
	if len(parts) != 3 || parts[0] == "" {
		return nil, errors.New("malformed envelope candidate")
	}
	share, err := strconv.ParseUint(parts[1], 10, 32)
	if err != nil || share == 0 {
		return nil, errors.New("invalid candidate share number")
	}
	amount, err := strconv.ParseUint(parts[2], 10, 64)
	if err != nil || amount == 0 {
		return nil, errors.New("invalid candidate amount")
	}
	return &EnvelopeReservation{EnvelopeID: id, UID: uid, Generation: generation, Token: parts[0], ShareNo: uint32(share), Amount: amount}, nil
}

const envelopeReleaseScript = envelopeCacheValidationScript + `
if not keytype(KEYS[1],'hash') then return -1 end
if redis.call('HGET',KEYS[1],'generation')~=ARGV[1] then return 0 end
if not valid() then redis.call('HSET',KEYS[1],'ready','0');return -1 end
local value=redis.call('HGET',KEYS[3],ARGV[2])
if value~=ARGV[3] then return 0 end
redis.call('HDEL',KEYS[3],ARGV[2]);redis.call('ZREM',KEYS[4],ARGV[2])
if ARGV[4]=='1' and redis.call('HGET',KEYS[1],'ready')=='1' and tonumber(ARGV[5])<tonumber(redis.call('HGET',KEYS[1],'expires') or '0') then
 redis.call('RPUSH',KEYS[2],ARGV[6]);local ttl=redis.call('PTTL',KEYS[1]);if ttl>0 then redis.call('PEXPIRE',KEYS[2],ttl) end
end
return 1`

func (c *envelopeClaims) Confirm(ctx context.Context, r *EnvelopeReservation) error {
	return c.Release(ctx, r, false, 0)
}
func (c *envelopeClaims) Release(ctx context.Context, r *EnvelopeReservation, requeue bool, dbNow uint64) error {
	if r == nil {
		return errors.New("reservation is required")
	}
	restore := "0"
	if requeue {
		restore = "1"
	}
	candidate := strconv.FormatUint(uint64(r.ShareNo), 10) + ":" + strconv.FormatUint(r.Amount, 10)
	result, err := c.redis.Raw().Eval(ctx, envelopeReleaseScript, c.keys(r.EnvelopeID, r.Generation), r.Generation, strconv.FormatUint(r.UID, 10), r.Token+":"+candidate, restore, strconv.FormatUint(dbNow, 10), candidate).Int()
	if err != nil {
		return fmt.Errorf("resolve envelope candidate: %w", err)
	}
	if result == -1 {
		return ErrEnvelopeNotReady
	}
	return nil
}
func (c *envelopeClaims) Expired(ctx context.Context, id uint64, limit int) ([]*EnvelopeReservation, error) {
	generation, err := c.generation(ctx, id)
	if errors.Is(err, redis.Nil) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	keys := c.keys(id, generation)
	now, err := c.redis.Raw().Time(ctx).Result()
	if err != nil {
		return nil, err
	}
	uids, err := c.redis.Raw().ZRangeByScore(ctx, keys[3], &redis.ZRangeBy{Min: "-inf", Max: strconv.FormatInt(now.UnixMilli(), 10), Count: int64(limit)}).Result()
	if err != nil {
		return nil, err
	}
	result := make([]*EnvelopeReservation, 0, len(uids))
	for _, user := range uids {
		uid, err := strconv.ParseUint(user, 10, 64)
		if err != nil {
			return nil, err
		}
		value, err := c.redis.Raw().HGet(ctx, keys[2], user).Result()
		if errors.Is(err, redis.Nil) {
			if err := c.redis.Raw().ZRem(ctx, keys[3], user).Err(); err != nil {
				return nil, err
			}
			continue
		}
		if err != nil {
			return nil, err
		}
		reservation, err := decodeReservation(id, uid, generation, value)
		if err != nil {
			return nil, err
		}
		result = append(result, reservation)
	}
	return result, nil
}

const envelopeStateScript = envelopeCacheValidationScript + `
if not keytype(KEYS[1],'hash') or redis.call('HGET',KEYS[1],'generation')~=ARGV[1] or
 redis.call('HGET',KEYS[1],'ready')~='1' or not valid() then return {} end
return {tostring(redis.call('LLEN',KEYS[2])),tostring(redis.call('HLEN',KEYS[3])),redis.call('HGET',KEYS[1],'expires')}`

func (c *envelopeClaims) State(ctx context.Context, id uint64) (*EnvelopeCacheState, error) {
	generation, err := c.generation(ctx, id)
	if err != nil {
		return nil, err
	}
	if generation == "" {
		return &EnvelopeCacheState{}, nil
	}
	values, err := c.redis.Raw().Eval(ctx, envelopeStateScript, c.keys(id, generation), generation).StringSlice()
	if err != nil {
		return nil, err
	}
	if len(values) == 0 {
		return &EnvelopeCacheState{}, nil
	}
	if len(values) != 3 {
		return nil, errors.New("invalid envelope state response")
	}
	available, err := strconv.ParseInt(values[0], 10, 64)
	if err != nil {
		return nil, err
	}
	reserved, err := strconv.ParseInt(values[1], 10, 64)
	if err != nil {
		return nil, err
	}
	expires, err := strconv.ParseUint(values[2], 10, 64)
	if err != nil {
		return nil, err
	}
	return &EnvelopeCacheState{Ready: true, Available: available, Reserved: reserved, Expires: expires}, nil
}
