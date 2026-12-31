# seqb 工具包

独立本地 Go module：`seqb`，不依赖 OpenIM 仓库的模块路径。

提供 `Open(ctx, cfg)` 和 `Next(ctx, id)`：调用方配置连接后直接获取 seq ID，MySQL 事务、Redis Lua、补段、客户端安全选项和连接释放均由包内处理。支持单机 Redis 和 Redis Cluster。默认采用 MySQL 预留号段、Redis 共享计数器、双号段预加载，所有实例消费同一个分组计数器，不在本地内存中发号。

## 接入

在调用方项目引用本地模块（发布前使用本地 replace）：

```sh
go mod edit -require=seqb@v0.0.0
go mod edit -replace=seqb=/absolute/path/swallow/pkg/seqb
go mod tidy
```

先在目标 MySQL 主库手动执行 [schema.sql](schema.sql)：

```sh
mysql -h127.0.0.1 -P33307 -uroot -p seq_demo < /absolute/path/swallow/pkg/seqb/schema.sql
```

表使用 DSN 指定的 MySQL 数据库；所有实例必须指向同一组表。运行时账号需具备两张表的 SELECT、INSERT、UPDATE 权限，无需建表权限。`Open` 不建库、不执行 DDL，只验证连接并登记命名空间；缺表时初始化返回错误。表结构由部署方维护，已有数据不得降低 `high_watermark`。

业务代码只依赖 `seqb`，不需要导入 GORM 或 go-redis：

```go
import (
    "context"
    "seqb"
)

func example(ctx context.Context, mysqlDSN string) (int64, error) {
    cfg := seqb.DefaultConfig()
    cfg.Namespace = "messages"
    cfg.MySQL.DSN = mysqlDSN
    cfg.Redis.Addrs = []string{"127.0.0.1:6379"}

    generator, err := seqb.Open(ctx, cfg)
    if err != nil {
        return 0, err
    }
    defer generator.Close()

    return generator.Next(ctx, "1") // 首次返回 1，后续按分组递增。
}
```

实际服务在启动时创建一个分配器，复用它处理并发调用；退出时先停止取号并等待在途调用结束，再 `Close()`。初始化失败自动清理已创建的连接；`Close` 幂等停止后台任务并关闭包内连接。启动 context 仅控制初始化，初始化完成后不会因该 context 取消而关闭分配器；取号使用每次调用的 context。

`id` 是会话 ID 的规范十进制字符串（0..18446744073709551615，不允许前导零、符号或其他字符），存储为 `BIGINT UNSIGNED`，各分组从 1 独立计数，不是跨分组全局唯一 ID。批量使用 `Allocate(ctx, id, n)`，返回包含首尾的连续区间；消息发送或落库失败不回收 seq。

## Redis Cluster

仅修改配置，取号 API 相同；单地址集群也须显式设置模式：

```go
cfg.Redis.Mode = seqb.RedisCluster
cfg.Redis.Addrs = []string{"127.0.0.1:16380", "127.0.0.1:16381", "127.0.0.1:16382"}
```

`Redis.Username`、`Redis.Password` 可配置认证，`Redis.DB` 仅单机支持。包内禁止命令隐式重试和只读路由，自动设置所需客户端选项；每个分组的 state 和 lock 使用相同 hash tag，同组 key 总在同一 slot。发生 MOVED/ASK、主从切换或网络错误时调用报错，拓扑仍可刷新，后续调用可继续尝试。失败的请求可能已经消耗 ID，包不提供业务请求幂等性。

## API 与配置

| API | 职责 |
| --- | --- |
| `Open(ctx, cfg)` | 创建、检查并管理连接，注册命名空间；不建表 |
| `Next(ctx, id)` | 获取单个 seq ID |
| `Allocate(ctx, id, n)` | 返回连续闭区间 `Range{Start, End}` |
| `Close()` | 幂等停止预加载，关闭 Open 创建的连接 |
| `New(ctx, db, rdb, cfg)` | 高级用法：借用已有根数据库和 Redis 客户端，不关闭它们 |
| `Malloc(ctx, id, n)` | 兼容接口：返回分配前的 seq；`n=0` 查询游标 |
| `Warm(ctx, id)` | 可选预生成当前段和备用段，不消费 seq |
| `Status(ctx, id)` | 诊断游标、MySQL 预留上界和游标是否已知 |
| `Migrate(ctx, db)` | 可选部署工具；常规接入直接手动执行 schema.sql |

`DefaultConfig()`：`Namespace="demo"`、`Mode=ModeFast`、`BlockSize=10000`、`PrefetchThreshold=2000`、`Workers=4`。单次批量大小为 1..BlockSize。MySQL 默认最大连接 32、空闲连接 8、存活时间 10 分钟，DSN 必填；Redis 默认单机 `127.0.0.1:6379`，`Redis.PoolSize` 默认100，最大活跃连接使用该容量；`Redis.MaxIdleConns` 独立设置最大空闲连接，零值沿用容量，且不能超过容量。Cluster按每节点计算，`PoolSize` 零值使用100。配置中勿提交真实凭据。

同一业务的实例必须连接同一个 MySQL 主库和同一个 Redis 单机/集群，使用相同的命名空间、模式和号段大小。后两项登记在 MySQL，启动时不一致会报错。命名空间隔离计数，不能随意更换已有业务的命名空间，否则从 1 重新开始。

`ModeFast`：正常取号通过 Redis Lua，MySQL 参与补段。`ModeStrict`：每次通过 MySQL 独立事务分配，无 Redis、无预生成；Open 不创建或验证 Redis。这是独立部署模式，不能自动降级或在同一命名空间混用。

需要接入已有连接管理器时仍可使用 `New`。传入的 `db` 必须是 MySQL 主库根句柄，不能是外层事务；单机 go-redis 必须 `MaxRetries:-1`，Cluster 还须 `MaxRedirects:-1` 且不能只读路由，并建议启用 `ContextTimeoutEnabled:true`。自定义客户端也须遵守相同约束。包不修改共享连接池或客户端选项；MySQL 预留独立提交后才发布到 Redis。使用仓库服务的 data 层接入时，应借用现有连接管理资源。

## 代码结构

- `open.go`：独立连接创建、验证和失败清理。
- `allocator.go`：公开取号方法与生命周期。
- `config.go`：连接配置、发号策略和模式常量。
- `store.go`、`redis.go`：内部持久化和客户端约束。
- `prefetch.go`、`scripts.go`、`scripts/*.lua`：后台补段、分布式锁和原子发号。
- `status.go`：可选诊断游标。
- `cmd/seq`：HTTP 演示和压测，常规命令使用 Open；显式 init 才建库和建表。
- `cmd/seq-test`：200 并发取号落库示例，将每次获取的 seq 写入 MySQL，供查询重复值。

## 连续性和恢复

正常运行时同一会话在多个实例间连续、不重复、无倒退；批次跨越相邻号段时也连续。连续性按 Lua 的执行顺序定义，并发响应可能乱序到达。消息发送失败、取号结果丢失或补段失败时允许空洞，不回收不确定的 seq。

每次分配和发布都在 Lua 内读取实际执行 Redis 进程的 `run_id`；号段和补段锁绑定该身份。重启/切换后，恢复的旧状态会被作废，再从 MySQL 预留上界之后补段。重启前暂停的发布者即使持有恢复的旧锁也不能发布。旧版本没有身份字段的状态同样作废，升级时可能跳号。Redis ACL 必须允许 `INFO` 和脚本使用的命令；取号读取采用 `HMGET`，按命令白名单配置时须允许该命令。不允许时直接报错。

- MySQL 不可用：仍可消费当前 Redis 进程中已发布的号段，耗尽后报错。
- Redis 不可用：直接报错，禁止绕过共享游标临时通过 MySQL 发号。
- Redis 重启后 MySQL 不可用：禁止消费恢复的旧段。
- 同一 Redis 进程内人为回滚缓存：不在身份检测范围，须停止发号、清除该命名空间的旧 state/lock 后恢复。
- MySQL 旧备份回滚：可能降低预留上界，不能直接恢复发号；生产 MySQL HA 必须保持已确认提交不丢失。
- Cluster 主从切换：需隔离旧写主；不会因为支持 Cluster 就获得分区场景下的全局顺序保证。槽迁移可能作废旧节点的剩余号段，允许跳号。

`Status` 中的 `cursor` 和 `reserved_upper_bound` 都不是“消息成功落库的最大 seq”。缓存缺失/过期身份被作废时，返回 MySQL 上界且 `cursor_known=false`。业务应单独维护消息提交进度。

Lua 的精度上限显式限制为 `2^53-1`；SQL 拒绝溢出。启动检查 `innodb_flush_log_at_trx_commit=1`，每次 MySQL 预留在独立事务中提交；补段受 3 秒 context 限制，不修改借用连接的会话设置。补段锁 10 秒；冷路径最多等待 10 秒，并响应调用方取消。

普通取号一次读取共享状态，仅写入游标；切段时才更新当前段上界。一次请求内复用 Redis key，补段确认发布成功后立即重试取号，并省略已由发布脚本完成的解锁。竞争中或发布被拒绝时仍等待 5 毫秒后重试；发布出错或结果不确定时仍按 token 清理锁。

纯取号性能使用 `bench` 测量，`seq-test` 的耗时还包含逐条 MySQL 写入：

```sh
go run ./cmd/seq bench -namespace seq-bench -clients 4 -concurrency 200 -requests 100000
```

`bench` 预热后测量同一分组，输出吞吐、p50、p99 和空洞数，并检查重复区间。对比时使用相同连接、并发、号段配置和请求数，交替多轮运行；同时检查冷启动、跨段、重启恢复和 Cluster 测试，不能用单轮吞吐代替正确性验证。

## 演示命令

```sh
cd pkg/seqb
go run ./cmd/seq init
go run ./cmd/seq warm -conversation 1
go run ./cmd/seq alloc -conversation 1 -count 3
go run ./cmd/seq serve -listen 127.0.0.1:8088
```

演示默认连接为 `root:lark@tcp(127.0.0.1:33307)/seq_demo?charset=utf8mb4` 和 Redis `127.0.0.1:6379`。通过 `-mysql`/`SEQ_MYSQL_DSN`、`-redis`/`SEQ_REDIS_ADDR` 覆盖；Redis 多个逗号分隔地址创建 ClusterClient。只有 `init` 创建独立 `seq_demo` 数据库并迁移。演示 HTTP 提供 `POST /allocate`、`POST /warm`、`GET /status`，默认仅监听 loopback。退出时先等待在途请求排空，再关闭分配器及其由命令层创建的依赖。

## 验证

```sh
go test ./...
go vet ./...
SEQ_INTEGRATION=1 go test -race -count=1 -v ./...
```

测试创建并清理独立命名空间，不执行 FLUSHDB。覆盖多实例连续性、跨段批次、恢复保护、依赖关闭边界、外部事务拒绝、共享 MySQL 设置不变、HTTP 排空等。

本地三主三从 Cluster（六节点共用一个容器，仅用于测试）：

```sh
docker compose -p seq-tests -f test/cluster.compose.yml up -d
docker compose -p seq-tests -f test/cluster.compose.yml exec -T redis-cluster \
  valkey-cli --cluster create \
  127.0.0.1:16380 127.0.0.1:16381 127.0.0.1:16382 \
  127.0.0.1:16383 127.0.0.1:16384 127.0.0.1:16385 \
  --cluster-replicas 1 --cluster-yes
SEQ_INTEGRATION=1 SEQ_CLUSTER_ADDRS=127.0.0.1:16380,127.0.0.1:16381,127.0.0.1:16382 \
  go test -race -count=1 -v ./...
docker compose -p seq-tests -f test/cluster.compose.yml down -v
```

真实旧快照恢复使用另一个独立容器，不能指定业务 Redis：

```sh
docker run -d --name seq-recovery-test -p 127.0.0.1:16388:6379 \
  valkey/valkey:9.1.2 valkey-server --save '' --appendonly no
SEQ_INTEGRATION=1 SEQ_REDIS_ADDR=127.0.0.1:16388 \
  SEQ_RESTART_REDIS_CONTAINER=seq-recovery-test \
  go test -race -count=1 -v -run TestRedisRestartRestoredSnapshot .
docker rm -f -v seq-recovery-test
```

实现依据：[GORM 事务](https://gorm.io/docs/transactions.html)、[Redis Lua](https://redis.io/docs/latest/develop/programmability/eval-intro/)、[Redis INFO 身份](https://redis.io/docs/latest/commands/info/)。

### 已有会话水位

`NextAfter(ctx, id, floor)` 返回严格大于 `floor` 的号码。Redis 原子跳过当前及备用段内的旧号，
补段时 MySQL 在行锁内以 `max(high_watermark, floor)` 预留，开销不随旧水位大小增长。
不同序号用途应使用不同命名空间，保持 `conv_id` 为数值会话 ID。`floor` 和预留号段均不回退。

## 跨会话批量严格发号

`NextBatchAfter(ctx, map[string]int64)`仅支持strict模式，每批最多500个不同会话，每个会话返回一个严格大于自身floor和持久水位的SEQ。按数值ID排序初始化及锁定计数器，批量更新在独立MySQL事务提交；通过BatchResult.Values/Failures分别返回成功号码和单会话失败；计数器耗尽仅过滤该会话，整次SQL或提交错误才返回方法error。与NextAfter共用计数器及锁，不依赖Redis、不建立新表；提交结果未知或业务事务回滚产生的号码不可回收。

无外部依赖验证：`env -u GOROOT go test ./...`。真实批量/单条并发及单会话耗尽过滤：设置SEQ_INTEGRATION=1、SEQ_MYSQL_DSN、SEQ_REDIS_ADDR后运行`go test -race -run '^TestBatch' ./...`，只使用隔离测试库。
