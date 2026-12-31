package xredis

import (
	"context"
	"errors"
	"reflect"
	"testing"
	"time"

	"github.com/redis/go-redis/v9"

	"lark/pkg/conf"
)

// Hooks exercise command construction and pipeline results without a Redis server.
type redisTestHook struct {
	process  func(redis.Cmder) error
	pipeline func([]redis.Cmder) error
}

func (h redisTestHook) DialHook(next redis.DialHook) redis.DialHook { return next }
func (h redisTestHook) ProcessHook(next redis.ProcessHook) redis.ProcessHook {
	return func(_ context.Context, cmd redis.Cmder) error { return h.process(cmd) }
}
func (h redisTestHook) ProcessPipelineHook(next redis.ProcessPipelineHook) redis.ProcessPipelineHook {
	return func(_ context.Context, cmds []redis.Cmder) error { return h.pipeline(cmds) }
}
func testRedisClients(t *testing.T, hook redisTestHook, run func(*testing.T, RedisIface)) {
	t.Helper()
	for _, cluster := range []bool{false, true} {
		name := "single"
		if cluster {
			name = "cluster"
		}
		t.Run(name, func(t *testing.T) {
			var client RedisIface
			if cluster {
				c := redis.NewClusterClient(&redis.ClusterOptions{Addrs: []string{"localhost:6379"}})
				c.AddHook(hook)
				t.Cleanup(func() { _ = c.Close() })
				client = &RedisCluster{Client: &Client{client: c, prefix: "test:"}}
			} else {
				c := redis.NewClient(&redis.Options{Addr: "localhost:6379"})
				c.AddHook(hook)
				t.Cleanup(func() { _ = c.Close() })
				client = &RedisSingle{Client: &Client{client: c, prefix: "test:"}}
			}
			run(t, client)
		})
	}
}
func TestInstanceCommands(t *testing.T) {
	var got []interface{}
	hook := redisTestHook{process: func(cmd redis.Cmder) error { got = cmd.Args(); return nil }}
	testRedisClients(t, hook, func(t *testing.T, r RedisIface) {
		cases := []struct {
			name string
			run  func()
			want []interface{}
		}{
			{"set", func() { _ = r.Set("key", "value", 0) }, []interface{}{"set", "test:key", "value"}},
			{"set keep ttl", func() { _ = r.Set("key", "value", redis.KeepTTL) }, []interface{}{"set", "test:key", "value", "keepttl"}},
			{"get", func() { _, _ = r.Get("key") }, []interface{}{"get", "test:key"}},
			{"right pop", func() { _, _ = r.RPop("key") }, []interface{}{"rpop", "test:key"}},
			{"sequence get", func() { _, _ = r.GetMaxSeqID(42) }, []interface{}{"get", r.RealKey("MSG:SEQ_ID:{42}")}},
			{"pop max", func() { r.ZPopMax("key", 2) }, []interface{}{"zpopmax", "test:key", int64(2)}},
			{"pop min", func() { r.ZPopMin("key", 2) }, []interface{}{"zpopmin", "test:key", int64(2)}},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				tc.run()
				if !reflect.DeepEqual(got, tc.want) {
					t.Fatalf("got %v, want %v", got, tc.want)
				}
			})
		}
		r.GeoRadius("geo", 0, 0, &redis.GeoRadiusQuery{Radius: 1, Unit: "km"})
		if got[1] != "test:geo" {
			t.Fatalf("GeoRadius key: %v", got)
		}
		if err := r.MSet(map[string]interface{}{"raw:key": "value"}); err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(got, []interface{}{"mset", "raw:key", "value"}) {
			t.Fatalf("MSet args: %v", got)
		}
	})
}

func TestCHMSetExpiration(t *testing.T) {
	var got [][]interface{}
	hook := redisTestHook{process: func(cmd redis.Cmder) error {
		got = append(got, cmd.Args())
		return nil
	}}
	testRedisClients(t, hook, func(t *testing.T, r RedisIface) {
		for _, expire := range []time.Duration{0, 1500 * time.Millisecond} {
			got = nil
			if err := r.CHMSet("key", map[string]interface{}{"field": "value"}, expire); err != nil {
				t.Fatal(err)
			}
			want := [][]interface{}{{"hset", "test:key", "field", "value"}}
			if expire > 0 {
				want = append(want, []interface{}{"pexpire", "test:key", int64(1500)})
			}
			if !reflect.DeepEqual(got, want) {
				t.Fatalf("commands=%v, want %v", got, want)
			}
		}
	})
}

func TestCHMSetWriteFailure(t *testing.T) {
	wrongType := errors.New("WRONGTYPE")
	var expired bool
	hook := redisTestHook{
		process: func(cmd redis.Cmder) error {
			if cmd.Name() == "hset" {
				return wrongType
			}
			expired = true
			return nil
		},
		pipeline: func(cmds []redis.Cmder) error {
			for _, cmd := range cmds {
				if cmd.Name() == "hset" {
					cmd.SetErr(wrongType)
				} else {
					expired = true
				}
			}
			return wrongType
		},
	}
	testRedisClients(t, hook, func(t *testing.T, r RedisIface) {
		expired = false
		err := r.CHMSet("key", map[string]interface{}{"field": "value"}, time.Second)
		if !errors.Is(err, wrongType) {
			t.Fatalf("error=%v, want %v", err, wrongType)
		}
		if expired {
			t.Fatal("failed hash write changed the existing key's expiration")
		}
	})
}

func TestDel(t *testing.T) {
	commandErr := errors.New("delete failed")
	for _, wantErr := range []error{nil, commandErr} {
		var commands [][]interface{}
		var pipelined bool
		hook := redisTestHook{
			process: func(cmd redis.Cmder) error {
				commands = append(commands, cmd.Args())
				return wantErr
			},
			pipeline: func(cmds []redis.Cmder) error {
				pipelined = true
				for _, cmd := range cmds {
					commands = append(commands, cmd.Args())
				}
				return wantErr
			},
		}
		testRedisClients(t, hook, func(t *testing.T, r RedisIface) {
			commands, pipelined = nil, false
			if err := r.Del(); err != nil || len(commands) != 0 {
				t.Fatalf("empty Del: commands=%v, err=%v", commands, err)
			}
			keys := []string{"{a}", "{b}"}
			if err := r.Del(keys...); !errors.Is(err, wantErr) {
				t.Fatalf("error = %v, want %v", err, wantErr)
			}
			if !reflect.DeepEqual(keys, []string{"{a}", "{b}"}) {
				t.Fatalf("Del mutated input: %v", keys)
			}
			want := [][]interface{}{{"del", "test:{a}", "test:{b}"}}
			if !r.Single() {
				want = [][]interface{}{{"del", "test:{a}"}, {"del", "test:{b}"}}
			}
			if !reflect.DeepEqual(commands, want) || pipelined != !r.Single() {
				t.Fatalf("commands=%v, pipelined=%v; want %v", commands, pipelined, want)
			}
		})
	}
}
func TestBatchLengthMismatch(t *testing.T) {
	testRedisClients(t, redisTestHook{}, func(t *testing.T, r RedisIface) {
		for name, err := range map[string]error{
			"CSet":       r.CSet([]string{"key"}, nil, 0),
			"CSets":      r.CSets([]string{"key"}, []interface{}{1}, nil),
			"CBatchHSet": r.CBatchHSet([]string{"key"}, "field", nil),
			"CHDel":      r.CHDel([]string{"key"}, nil),
		} {
			if err == nil {
				t.Errorf("%s accepted mismatched lengths", name)
			}
		}
	})
}

func TestBatchCommands(t *testing.T) {
	failure := errors.New("pipeline failed")
	for _, tc := range []struct {
		name string
		run  func(RedisIface, []string) error
		want []interface{}
	}{
		{"unlink", func(r RedisIface, keys []string) error { return r.CUnlink(keys) }, []interface{}{"unlink", "test:key"}},
		{"set", func(r RedisIface, keys []string) error {
			values := make([]interface{}, len(keys))
			for i := range values {
				values[i] = "value"
			}
			return r.CSet(keys, values, redis.KeepTTL)
		}, []interface{}{"set", "test:key", "value", "keepttl"}},
		{"sets", func(r RedisIface, keys []string) error {
			values := make([]interface{}, len(keys))
			expires := make([]time.Duration, len(keys))
			for i := range values {
				values[i], expires[i] = "value", 1500*time.Millisecond
			}
			return r.CSets(keys, values, expires)
		}, []interface{}{"set", "test:key", "value", "px", int64(1500)}},
		{"hash set", func(r RedisIface, keys []string) error {
			return r.CBatchHSet(keys, "field", make([]string, len(keys)))
		}, []interface{}{"hset", "test:key", "field", ""}},
		{"hash delete", func(r RedisIface, keys []string) error {
			return r.CHDel(keys, make([]string, len(keys)))
		}, []interface{}{"hdel", "test:key", ""}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			hook := redisTestHook{pipeline: func(cmds []redis.Cmder) error {
				if len(cmds) != 1 || !reflect.DeepEqual(cmds[0].Args(), tc.want) {
					t.Fatalf("commands=%v, want %v", cmds, tc.want)
				}
				return failure
			}}
			testRedisClients(t, hook, func(t *testing.T, r RedisIface) {
				if err := tc.run(r, nil); err != nil {
					t.Fatalf("empty batch: %v", err)
				}
				if err := tc.run(r, []string{"key"}); !errors.Is(err, failure) {
					t.Fatalf("error=%v, want %v", err, failure)
				}
			})
		})
	}
}

func TestSlotMGet(t *testing.T) {
	hook := redisTestHook{pipeline: func(cmds []redis.Cmder) error {
		if len(cmds) != 1 || !reflect.DeepEqual(cmds[0].Args(), []interface{}{"mget", "raw:a", "raw:b"}) {
			t.Fatalf("unexpected commands: %v", cmds)
		}
		cmds[0].(*redis.SliceCmd).SetVal([]interface{}{"value", nil})
		return nil
	}}
	testRedisClients(t, hook, func(t *testing.T, r RedisIface) {
		got, err := r.SlotMGet(map[uint16][]string{1: {"raw:a", "raw:b"}})
		if err != nil || !reflect.DeepEqual(got, []interface{}{"value", nil}) {
			t.Fatalf("results=%v, err=%v", got, err)
		}
	})
}

func TestCMGet(t *testing.T) {
	wrongType := errors.New("WRONGTYPE")
	for _, tc := range []struct {
		name    string
		errs    []error
		wantErr error
	}{
		{"missing", []error{nil, redis.Nil, nil}, nil},
		{"missing before failure", []error{redis.Nil, wrongType, nil}, wrongType},
		{"failure", []error{wrongType, nil, nil}, wrongType},
	} {
		t.Run(tc.name, func(t *testing.T) {
			hook := redisTestHook{pipeline: func(cmds []redis.Cmder) error {
				var first error
				for i, cmd := range cmds {
					if cmd.Args()[1] != []string{"test:a", "test:b", "test:c"}[i] {
						t.Errorf("unexpected key: %v", cmd.Args())
					}
					cmd.SetErr(tc.errs[i])
					if tc.errs[i] == nil {
						cmd.(*redis.StringCmd).SetVal("value")
					}
					if first == nil {
						first = tc.errs[i]
					}
				}
				return first
			}}
			testRedisClients(t, hook, func(t *testing.T, r RedisIface) {
				got, err := r.CMGet([]string{"a", "b", "c"})
				if !errors.Is(err, tc.wantErr) {
					t.Fatalf("got error %v, want %v", err, tc.wantErr)
				}
				if err == nil && !reflect.DeepEqual(got, []string{"value", "", "value"}) {
					t.Fatalf("unexpected results: %v", got)
				}
			})
		})
	}
}

func TestScriptAndListArguments(t *testing.T) {
	var got []interface{}
	hook := redisTestHook{process: func(cmd redis.Cmder) error { got = cmd.Args(); return nil }}
	testRedisClients(t, hook, func(t *testing.T, r RedisIface) {
		_ = r.EvalSha("sha", []string{"raw:key"}, []interface{}{"a", "b"})
		if !reflect.DeepEqual(got, []interface{}{"evalsha", "sha", 1, "raw:key", "a", "b"}) {
			t.Fatalf("script args: %v", got)
		}
		_, _ = r.LPush("key", "a", "b")
		if !reflect.DeepEqual(got, []interface{}{"lpush", "test:key", "a", "b"}) {
			t.Fatalf("list args: %v", got)
		}
		for _, value := range []interface{}{"replacement", int64(42)} {
			_, _ = r.LSet("key", -1, value)
			if !reflect.DeepEqual(got, []interface{}{"lset", "test:key", int64(-1), value}) {
				t.Fatalf("LSet args: %v", got)
			}
		}
	})
}

func TestNewClientRejectsInvalidConfig(t *testing.T) {
	for _, tc := range []struct {
		name string
		cfg  *conf.Redis
		want string
	}{
		{"nil", nil, "redis address is required"},
		{"no addresses", &conf.Redis{}, "redis address is required"},
		{"empty address", &conf.Redis{Address: []string{" "}}, "redis address is empty"},
		{"negative database", &conf.Redis{Address: []string{"localhost:6379"}, Db: -1}, "redis database must not be negative"},
		{"cluster database", &conf.Redis{Address: []string{"localhost:6379"}, Db: 1}, "redis cluster only supports database 0"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			client, err := NewClient(context.Background(), tc.cfg)
			if client != nil {
				_ = client.Close()
				t.Fatal("invalid config returned a client")
			}
			if err == nil || err.Error() != tc.want {
				t.Fatalf("error = %v, want %q", err, tc.want)
			}
		})
	}
}

func TestContextView(t *testing.T) {
	raw := redis.NewClient(&redis.Options{Addr: "127.0.0.1:1"})
	defer raw.Close()
	client := &Client{client: raw, prefix: "test:"}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err := client.WithContext(ctx).Get("key")
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("error = %v", err)
	}
	if client.context().Err() != nil {
		t.Fatal("context view changed original client")
	}
}
