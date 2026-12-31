package xredis

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/go-redsync/redsync/v4"
	"github.com/redis/go-redis/v9"

	"lark/pkg/constant"
)

// Client shares command behavior between standalone and cluster clients.
// Raw multi-key commands (MGet, MSet, SlotMGet, EvalSha) retain raw-key semantics.
type Client struct {
	client   redis.UniversalClient
	redsSync *redsync.Redsync
	prefix   string
	ctx      context.Context
}

func (r *Client) context() context.Context {
	if r.ctx != nil {
		return r.ctx
	}
	return context.Background()
}

// WithContext returns a lightweight view sharing the same connection pool.
func (r *Client) WithContext(ctx context.Context) *Client {
	copy := *r
	copy.ctx = ctx
	return &copy
}

// Raw exposes go-redis for commands that need explicit errors or other options.
func (r *Client) Raw() redis.UniversalClient { return r.client }
func (r *Client) Close() error               { return r.client.Close() }

func (r *Client) Single() bool {
	return r.GetSingleClient() != nil
}

func (r *Client) RealKey(key string) string {
	return r.prefix + key
}

func (r *Client) GetPrefix() string {
	return r.prefix
}

func (r *Client) GetClient() *redis.ClusterClient {
	c, _ := r.client.(*redis.ClusterClient)
	return c
}

func (r *Client) GetSingleClient() *redis.Client {
	c, _ := r.client.(*redis.Client)
	return c
}

func (r *Client) Pipeline() redis.Pipeliner {
	return r.client.Pipeline()
}

func (r *Client) Unlink(key string) error {
	return r.client.Unlink(r.context(), r.RealKey(key)).Err()
}

func (r *Client) TTL(key string) time.Duration {
	return r.client.TTL(r.context(), r.RealKey(key)).Val()
}

// Del deletes prefixed keys. Cluster deletions use independent commands so keys
// may span slots; the operation is not atomic across keys in cluster mode.
func (r *Client) Del(keys ...string) error {
	if len(keys) == 0 {
		return nil
	}
	if !r.Single() && len(keys) > 1 {
		ctx := r.context()
		_, err := r.client.Pipelined(ctx, func(pipe redis.Pipeliner) error {
			for _, key := range keys {
				pipe.Del(ctx, r.RealKey(key))
			}
			return nil
		})
		return err
	}
	realKeys := make([]string, len(keys))
	for i, k := range keys {
		realKeys[i] = r.RealKey(k)
	}
	return r.client.Del(r.context(), realKeys...).Err()
}

func (r *Client) CUnlink(keys []string) error {
	ctx := r.context()
	_, err := r.client.Pipelined(ctx, func(pipe redis.Pipeliner) error {
		for _, key := range keys {
			pipe.Unlink(ctx, r.RealKey(key))
		}
		return nil
	})
	return err
}

func (r *Client) KeyExists(key string) bool {
	return r.client.Exists(r.context(), r.RealKey(key)).Val() == 1
}

func (r *Client) Set(key string, value interface{}, expire time.Duration) error {
	return r.client.Set(r.context(), r.RealKey(key), value, expire).Err()
}

func (r *Client) CSet(keys []string, values []interface{}, expire time.Duration) error {
	if len(keys) != len(values) {
		return errors.New("xredis: keys and values length mismatch")
	}
	ctx := r.context()
	_, err := r.client.Pipelined(ctx, func(pipe redis.Pipeliner) error {
		for i, key := range keys {
			pipe.Set(ctx, r.RealKey(key), values[i], expire)
		}
		return nil
	})
	return err
}

func (r *Client) CSets(keys []string, values []interface{}, expires []time.Duration) error {
	if len(keys) != len(values) || len(values) != len(expires) {
		return errors.New("xredis: keys, values and expires length mismatch")
	}
	ctx := r.context()
	_, err := r.client.Pipelined(ctx, func(pipe redis.Pipeliner) error {
		for i, key := range keys {
			pipe.Set(ctx, r.RealKey(key), values[i], expires[i])
		}
		return nil
	})
	return err
}

func (r *Client) Expire(key string, expire time.Duration) error {
	return r.client.Expire(r.context(), r.RealKey(key), expire).Err()
}

func (r *Client) Get(key string) (val string, err error) {
	val, err = r.client.Get(r.context(), r.RealKey(key)).Result()
	if err == redis.Nil {
		err = nil
	}
	return
}

func (r *Client) MGet(keys []string) ([]interface{}, error) {
	return r.client.MGet(r.context(), keys...).Result()
}

func (r *Client) CMGet(keys []string) ([]string, error) {
	ctx := r.context()
	cmdList := make([]*redis.StringCmd, len(keys))
	_, err := r.client.Pipelined(ctx, func(pipe redis.Pipeliner) error {
		for i, key := range keys {
			cmdList[i] = pipe.Get(ctx, r.RealKey(key))
		}
		return nil
	})
	if err != nil && err != redis.Nil {
		return nil, err
	}
	list := make([]string, len(keys))
	for i, c := range cmdList {
		if cmdErr := c.Err(); cmdErr != nil && cmdErr != redis.Nil {
			return nil, cmdErr
		}
		list[i] = c.Val()
	}
	return list, nil
}

func (r *Client) SlotMGet(maps map[uint16][]string) ([]interface{}, error) {
	ctx := r.context()
	cmdList := make([]*redis.SliceCmd, 0, len(maps))
	_, err := r.client.Pipelined(ctx, func(pipe redis.Pipeliner) error {
		for _, keys := range maps {
			cmdList = append(cmdList, pipe.MGet(ctx, keys...))
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	list := make([]interface{}, 0)
	for _, c := range cmdList {
		list = append(list, c.Val()...)
	}
	return list, nil
}

func (r *Client) MSet(values ...interface{}) error {
	// MSET 是一个原子性(atomic)操作， 所有给定键都会在同一时间内被设置， 不会出现某些键被设置了但是另一些键没有被设置的情况。
	return r.client.MSet(r.context(), values...).Err()
}

func (r *Client) Incr(key string) (int64, error) {
	return r.client.Incr(r.context(), r.RealKey(key)).Result()
}

func (r *Client) Decr(key string) (int64, error) {
	return r.client.Decr(r.context(), r.RealKey(key)).Result()
}

func (r *Client) GetUint64(key string) (val uint64, err error) {
	val, err = r.client.Get(r.context(), r.RealKey(key)).Uint64()
	if err == redis.Nil {
		err = nil
	}
	return
}

func (r *Client) GetInt(key string) (val int, err error) {
	val, err = r.client.Get(r.context(), r.RealKey(key)).Int()
	if err == redis.Nil {
		err = nil
	}
	return
}

func (r *Client) GetInt64(key string) (val int64, err error) {
	val, err = r.client.Get(r.context(), r.RealKey(key)).Int64()
	if err == redis.Nil {
		err = nil
	}
	return
}

func (r *Client) HGetInt64(key, field string) (value int64, err error) {
	return r.client.HGet(r.context(), r.RealKey(key), field).Int64()
}

func (r *Client) HGetAll(key string) map[string]string {
	return r.client.HGetAll(r.context(), r.RealKey(key)).Val()
}

func (r *Client) HLen(key string) int64 {
	return r.client.HLen(r.context(), r.RealKey(key)).Val()
}

func (r *Client) HScan(key string, cursor uint64, match string, count int64) ([]string, uint64, error) {
	return r.client.HScan(r.context(), r.RealKey(key), cursor, match, count).Result()
}

func (r *Client) HSet(key string, value interface{}) error {
	return r.client.HSet(r.context(), r.RealKey(key), value).Err()
}

func (r *Client) HSetNX(key, field string, value interface{}) error {
	return r.client.HSetNX(r.context(), r.RealKey(key), field, value).Err()
}

func (r *Client) HDels(key string, fields []string) error {
	return r.client.HDel(r.context(), r.RealKey(key), fields...).Err()
}

func (r *Client) HDel(key string, field string) error {
	return r.client.HDel(r.context(), r.RealKey(key), field).Err()
}

func (r *Client) HMSet(key string, values map[string]string) error {
	return r.HSet(key, values)
}

func (r *Client) CHMSet(key string, values map[string]interface{}, expire time.Duration) error {
	ctx := r.context()
	key = r.RealKey(key)
	if err := r.client.HSet(ctx, key, values).Err(); err != nil {
		return err
	}
	if expire > 0 {
		return r.client.PExpire(ctx, key, expire).Err()
	}
	return nil
}

func (r *Client) CBatchHSet(keys []string, field string, values []string) error {
	if len(keys) != len(values) {
		return errors.New("xredis: keys and values length mismatch")
	}
	ctx := r.context()
	_, err := r.client.Pipelined(ctx, func(pipe redis.Pipeliner) error {
		for i, key := range keys {
			pipe.HSet(ctx, r.RealKey(key), field, values[i])
		}
		return nil
	})
	return err
}

func (r *Client) HMGet(key string, fields ...string) []interface{} {
	return r.client.HMGet(r.context(), r.RealKey(key), fields...).Val()
}

func (r *Client) HGet(key string, field string) (val string, err error) {
	val, err = r.client.HGet(r.context(), r.RealKey(key), field).Result()
	if err == redis.Nil {
		err = nil
	}
	return
}

func (r *Client) CHDel(keys []string, fields []string) error {
	if len(keys) != len(fields) {
		return errors.New("xredis: keys and fields length mismatch")
	}
	ctx := r.context()
	_, err := r.client.Pipelined(ctx, func(pipe redis.Pipeliner) error {
		for i, key := range keys {
			pipe.HDel(ctx, r.RealKey(key), fields[i])
		}
		return nil
	})
	return err
}

// Sequence ID
func (r *Client) GetMaxSeqID(chatId int64) (uint64, error) {
	key := constant.RK_MSG_SEQ_ID + fmt.Sprintf("{%d}", chatId)
	return r.GetUint64(key)
}

func (r *Client) IncrSeqID(chatId int64) (int64, error) {
	key := constant.RK_MSG_SEQ_ID + fmt.Sprintf("{%d}", chatId)
	return r.Incr(key)
}

func (r *Client) DecrSeqID(chatId int64) (int64, error) {
	key := constant.RK_MSG_SEQ_ID + fmt.Sprintf("{%d}", chatId)
	return r.Decr(key)
}

func (r *Client) SAdd(key string, members ...interface{}) error {
	return r.client.SAdd(r.context(), r.RealKey(key), members...).Err()
}

func (r *Client) SRem(key string, members ...interface{}) error {
	return r.client.SRem(r.context(), r.RealKey(key), members...).Err()
}

func (r *Client) SMembers(key string) []string {
	return r.client.SMembers(r.context(), r.RealKey(key)).Val()
}

func (r *Client) EvalSha(sha string, keys []string, args []interface{}) error {
	return r.client.EvalSha(r.context(), sha, keys, args...).Err()
}

func (r *Client) EvalShaResult(sha string, keys []string, args []interface{}) (interface{}, error) {
	return r.client.EvalSha(r.context(), sha, keys, args...).Result()
}

func (r *Client) ZAdd(key string, score float64, member string) error {
	return r.client.ZAdd(r.context(), r.RealKey(key), redis.Z{Score: score, Member: member}).Err()
}

func (r *Client) ZRem(key string, member string) error {
	return r.client.ZRem(r.context(), r.RealKey(key), member).Err()
}

func (r *Client) ZRevRange(key string, start int64, stop int64) []string {
	return r.client.ZRevRange(r.context(), r.RealKey(key), start, stop).Val()
}

func (r *Client) ZPopMax(key string, count int64) []redis.Z {
	return r.client.ZPopMax(r.context(), r.RealKey(key), count).Val()
}

func (r *Client) ZPopMin(key string, count int64) []redis.Z {
	return r.client.ZPopMin(r.context(), r.RealKey(key), count).Val()
}

func (r *Client) ZRevRangeByScore(key string, opt *redis.ZRangeBy) []string {
	return r.client.ZRevRangeByScore(r.context(), r.RealKey(key), opt).Val()
}

func (r *Client) ZMScore(key string, members ...string) []float64 {
	return r.client.ZMScore(r.context(), r.RealKey(key), members...).Val()
}

func (r *Client) ZRange(key string, start int64, stop int64) []string {
	return r.client.ZRange(r.context(), r.RealKey(key), start, stop).Val()
}

func (r *Client) ZRank(key, member string) (int64, error) {
	return r.client.ZRank(r.context(), r.RealKey(key), member).Result()
}

func (r *Client) GeoAdd(key string, geoLocation ...*redis.GeoLocation) error {
	return r.client.GeoAdd(r.context(), r.RealKey(key), geoLocation...).Err()
}

func (r *Client) GeoRadius(key string, longitude, latitude float64, query *redis.GeoRadiusQuery) []redis.GeoLocation {
	return r.client.GeoRadius(r.context(), r.RealKey(key), longitude, latitude, query).Val()
}

func (r *Client) NewMutex(key string, options ...redsync.Option) *redsync.Mutex {
	return r.redsSync.NewMutex(r.RealKey(key), options...)
}

func (r *Client) SetNX(key string, value interface{}, expiration time.Duration) (bool, error) {
	return r.client.SetNX(r.context(), r.RealKey(key), value, expiration).Result()
}

func (r *Client) ZIncrBy(key string, increment float64, member string) (float64, error) {
	return r.client.ZIncrBy(r.context(), r.RealKey(key), increment, member).Result()
}

func (r *Client) ZRangeByLex(key string, opt *redis.ZRangeBy) ([]string, error) {
	return r.client.ZRangeByLex(r.context(), r.RealKey(key), opt).Result()
}

func (r *Client) ZRangeByScore(key string, opt *redis.ZRangeBy) ([]string, error) {
	return r.client.ZRangeByScore(r.context(), r.RealKey(key), opt).Result()
}

func (r *Client) ZCard(key string) (int64, error) {
	return r.client.ZCard(r.context(), r.RealKey(key)).Result()
}

func (r *Client) LPush(key string, values ...interface{}) (int64, error) {
	return r.client.LPush(r.context(), r.RealKey(key), values...).Result()
}

func (r *Client) LPushX(key string, values ...interface{}) (int64, error) {
	return r.client.LPushX(r.context(), r.RealKey(key), values...).Result()
}

func (r *Client) LRange(key string, start, stop int64) ([]string, error) {
	return r.client.LRange(r.context(), r.RealKey(key), start, stop).Result()
}

func (r *Client) LSet(key string, index int64, value interface{}) (string, error) {
	return r.client.LSet(r.context(), r.RealKey(key), index, value).Result()
}

func (r *Client) LLen(key string) (int64, error) {
	return r.client.LLen(r.context(), r.RealKey(key)).Result()
}

func (r *Client) RPop(key string) (string, error) {
	return r.client.RPop(r.context(), r.RealKey(key)).Result()
}
