package seqb

import (
	"context"
	"errors"
	"maps"
	"sync/atomic"
	"testing"

	"github.com/redis/go-redis/v9"
)

type scriptHook struct {
	process func(context.Context, redis.Cmder, redis.ProcessHook) error
}

func (h scriptHook) DialHook(next redis.DialHook) redis.DialHook {
	return next
}

func (h scriptHook) ProcessPipelineHook(next redis.ProcessPipelineHook) redis.ProcessPipelineHook {
	return next
}

func (h scriptHook) ProcessHook(next redis.ProcessHook) redis.ProcessHook {
	return func(ctx context.Context, cmd redis.Cmder) error {
		return h.process(ctx, cmd, next)
	}
}

func matchesScript(cmd redis.Cmder, script *redis.Script, source string) bool {
	args := cmd.Args()
	if len(args) < 2 {
		return false
	}
	switch cmd.Name() {
	case "evalsha":
		return args[1] == script.Hash()
	case "eval":
		return args[1] == source
	default:
		return false
	}
}

func TestRefillPublicationCleanup(t *testing.T) {
	tests := []struct {
		name          string
		wantPublished bool
		wantError     bool
		wantUnlocks   int64
	}{
		{
			name:          "success",
			wantPublished: true,
		},
		{
			name:        "cancel after acquire",
			wantError:   true,
			wantUnlocks: 1,
		},
		{
			name:        "rejected publication",
			wantUnlocks: 1,
		},
		{
			name:        "lost publication reply",
			wantError:   true,
			wantUnlocks: 1,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			a := testAllocator(t, testConfig(t, ModeFast))
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			key, lock := a.keys(testID("cleanup"))
			var unlocks atomic.Int64
			a.rdb.AddHook(scriptHook{
				process: func(ctx context.Context, cmd redis.Cmder, next redis.ProcessHook) error {
					install := matchesScript(cmd, installScript, installLua)
					if install && tt.name == "rejected publication" {
						// 模拟锁租期结束后，另一发布者持有锁；清理不得删除继任者的锁。
						if err := a.rdb.Set(ctx, lock, "successor", refillLease).Err(); err != nil {
							return err
						}
					}
					err := next(ctx, cmd)
					if err != nil {
						return err
					}
					if matchesScript(cmd, unlockScript, unlockLua) {
						unlocks.Add(1)
					}
					if matchesScript(cmd, acquireScript, acquireLua) && tt.name == "cancel after acquire" {
						cancel()
					}
					if install && tt.name == "lost publication reply" {
						// 脚本已经发布并删除锁，但客户端没有收到成功确认。
						return errors.New("simulated lost publication reply")
					}
					return nil
				},
			})
			published, err := a.refill(ctx, testID("cleanup"), []string{key, lock}, 0, false)
			if published != tt.wantPublished || (err != nil) != tt.wantError || unlocks.Load() != tt.wantUnlocks {
				t.Fatalf("published=%v error=%v unlocks=%d", published, err, unlocks.Load())
			}
			value, err := a.rdb.Get(context.Background(), lock).Result()
			if tt.name == "rejected publication" {
				if err != nil || value != "successor" {
					t.Fatalf("successor lock changed: %q %v", value, err)
				}
			} else if !errors.Is(err, redis.Nil) {
				t.Fatalf("refill lock leaked: %q %v", value, err)
			}
		})
	}
}

func TestTakeSwitchAndStatus(t *testing.T) {
	a := testAllocator(t, testConfig(t, ModeFast))
	ctx := context.Background()
	if err := a.Warm(ctx, testID("switch")); err != nil {
		t.Fatal(err)
	}
	key, lock := a.keys(testID("switch"))
	keys := []string{key, lock}
	// 保留备用段时不应请求预加载；切段后即使达到阈值，也不能复用旧的存在标志。
	for i, count := range []int64{63, 64} {
		values, err := takeScript.Run(ctx, a.rdb, keys, count, a.cfg.PrefetchThreshold).Int64Slice()
		if err != nil || len(values) != 4 || values[0] != 0 || values[3] != int64(i) {
			t.Fatalf("count=%d result=%v error=%v", count, values, err)
		}
	}
	before, err := a.rdb.HGetAll(ctx, key).Result()
	if err != nil {
		t.Fatal(err)
	}
	if before["curr"] != "127" || before["last"] != "128" || before["next_start"] != "" {
		t.Fatalf("incorrect switched state: %v", before)
	}
	status, err := a.Status(ctx, testID("switch"))
	if err != nil || !status.CursorKnown || status.Cursor != 127 {
		t.Fatalf("incorrect status: %+v %v", status, err)
	}
	after, err := a.rdb.HGetAll(ctx, key).Result()
	if err != nil || !maps.Equal(before, after) {
		t.Fatalf("status modified state: before=%v after=%v error=%v", before, after, err)
	}
}
