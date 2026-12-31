package cache

import (
	"context"
	"strconv"
	"time"

	"github.com/bytedance/sonic"
	"github.com/redis/go-redis/v9"

	"lark/domain/po"
	"lark/pkg/common/xjwt"
	"lark/pkg/common/xredis"
)

type UserSessionCache interface {
	Save(ctx context.Context, session *po.UserSession) error
	Delete(ctx context.Context, uid int64, sessionID int64) error
	DeleteAll(ctx context.Context, uid int64) error
}

type userSessionCache struct {
	client *xredis.Client
}

func NewUserSessionCache(client *xredis.Client) UserSessionCache {
	return &userSessionCache{client: client}
}

// One hash per user makes revocation of all devices atomic and cluster-safe.
// Only login/refresh writes authorization state; middleware never refills it.
var saveSessionState = redis.NewScript(`
redis.call('HSET', KEYS[1], ARGV[1], ARGV[2])
local ttl = redis.call('PTTL', KEYS[1])
if ttl < tonumber(ARGV[3]) then redis.call('PEXPIRE', KEYS[1], ARGV[3]) end
return 1`)

func (c *userSessionCache) Save(ctx context.Context, session *po.UserSession) error {
	state, err := sonic.Marshal(xjwt.SessionState{
		Version:   session.TokenVer,
		ExpiresTs: session.ExpiresTs,
		Platform:  session.Platform,
	})
	if err != nil {
		return err
	}
	key := c.client.RealKey(xjwt.SessionStateKey(session.UID))
	ttl := time.Until(time.UnixMilli(session.ExpiresTs)).Milliseconds()
	return saveSessionState.Run(ctx, c.client.Raw(), []string{key},
		strconv.FormatInt(session.SessionID, 10), string(state), ttl,
	).Err()
}

func (c *userSessionCache) Delete(ctx context.Context, uid, sessionID int64) error {
	key := c.client.RealKey(xjwt.SessionStateKey(uid))
	return c.client.Raw().HDel(ctx, key, strconv.FormatInt(sessionID, 10)).Err()
}

func (c *userSessionCache) DeleteAll(ctx context.Context, uid int64) error {
	return c.client.WithContext(ctx).Del(xjwt.SessionStateKey(uid))
}
