package seqb

import (
	"context"
	_ "embed"
	"errors"

	"github.com/redis/go-redis/v9"
)

//go:embed scripts/take.lua
var takeLua string

//go:embed scripts/install.lua
var installLua string

//go:embed scripts/unlock.lua
var unlockLua string

//go:embed scripts/acquire.lua
var acquireLua string

var (
	takeScript    = redis.NewScript(takeLua)
	installScript = redis.NewScript(installLua)
	unlockScript  = redis.NewScript(unlockLua)
	acquireScript = redis.NewScript(acquireLua)
)

// take 同时用于分配和游标查询；n=0 时只验证状态，不消费序列号。
// 返回的 bool 表示共享游标可用；耗尽或缓存失效时由调用方补段。
func (a *Allocator) take(ctx context.Context, id string, keys []string, n int64) (Range, bool, error) {
	return a.takeAfter(ctx, id, keys, n, 0)
}

func (a *Allocator) takeAfter(ctx context.Context, id string, keys []string, n, floor int64) (Range, bool, error) {
	values, err := takeScript.Run(ctx, a.rdb, keys, n, a.cfg.PrefetchThreshold, floor).Int64Slice()
	if err != nil {
		return Range{}, false, err
	}
	if len(values) != 4 {
		return Range{}, false, errors.New("invalid allocation script result")
	}
	if values[0] == 2 {
		return Range{}, false, ErrExhausted
	}
	if values[0] != 0 {
		return Range{}, false, nil
	}
	if values[3] == 1 {
		a.enqueue(id)
	}
	return Range{
		Start: values[1] + 1,
		End:   values[2],
	}, true, nil
}
