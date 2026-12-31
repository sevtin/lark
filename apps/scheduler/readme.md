# 定时任务调度

`scheduler` 由根 Go 模块管理依赖，使用 robfig/cron 的六字段表达式（含秒）。不提供 HTTP 或 RPC 服务，不自动创建数据库或表。

## 部署约定

`apps/scheduler` 只部署单个实例，同一环境只运行一个调度进程，使用本进程同名任务防重入及共享并发配额。部署更新先停止并等待旧进程退出，再启动新进程，不采用新旧进程重叠运行的滚动方式；调度层不引入多实例选主或分布式调度锁。

单实例调度不代表业务只有一个触发源。过期监听、定时补偿、主动退还，以及RPC超时后仍可能继续执行的服务端操作都可能竞争同一业务；对应Redis业务锁、MySQL主单锁和幂等约束仍由wallet、red保留。

## 目录职责

应用根目录只保存说明文档，代码按职责放在以下目录，不另加服务或适配器层：

- `cmd`：解析配置路径、加载配置并运行 Fx 应用。
- `di`：用 Fx、`xdi.Mysql` 装配连接、任务执行器和调度生命周期。
- `internal/config`：读取MySQL、服务发现及内部RPC连接配置；调度参数不放YAML。
- `internal/scheduler`：任务注册、定时调度、防重入和执行记录，按文件区分具体职责。
- `internal/jobs`：钱包及红包退回补偿任务。

`Job` 只定义名称、Cron表达式和 `Run(ctx, args) error`。任务通过显式列表注册，不使用 init、全局连接或内嵌记录对象。任务业务与记录持久化分开，数据访问通过 domain，时钟可注入。

## 启动

在仓库根目录操作。先在 `configs/scheduler.yaml` 的 `mysql.db` 对应数据库执行 [schema_scheduler.sql](../../scripts/mysql/schema_scheduler.sql)。当前开发配置使用 chat 库，应用不会执行 DDL；已有表须按实际结构单独迁移。

```sh
go run ./apps/scheduler/cmd -cfg configs/scheduler.yaml
go build -o /tmp/swallow-scheduler ./apps/scheduler/cmd
/tmp/swallow-scheduler -cfg configs/scheduler.yaml
```

默认配置路径为 `configs/scheduler.yaml`，可用 `-cfg` 指定其他路径。启动后按已注册任务的表达式执行定时调度，日志输出到标准错误。

## 执行规则

记录字段使用 `job_name`（任务名称）、`cron_expr`（调度表达式）、`exec_status`（执行状态）、`result_msg`（结果说明）、`started_at`（开始时间）及 `finished_at`（结束时间）。每次实际执行保存一条记录。创建记录失败不运行任务；成功、error、panic、context 取消分别记录成功、失败、失败、停服取消。终态写入使用独立的5秒上下文，失败返回错误或记录日志，结果摘要最多512个字符。

`started_at`、`finished_at` 保留 DATETIME，NULL 分别表示未开始、未结束；`created_ts`、`updated_ts`、`deleted_ts` 使用 Unix 毫秒，删除时间为0表示未删除。记录不保存 PID。

同一调度实例中，同名任务运行期间跳过下一次触发。Cron按常规方式调度不同任务；任务必须响应 context 取消。SIGINT/SIGTERM 后停止调度、取消并等待执行，再关闭数据库，Fx停机预算15秒。实例只启动一次。

本应用按单实例部署约定运行，同名任务在本进程内防重入。强制终止、崩溃或数据库故障可能留下运行中记录，当前没有执行记录自动恢复或任务重试机制。执行记录按每次任务保存，不按用户或接收人写扩散；后续业务补偿按业务主单恢复，不依赖旧执行记录重放。

## 钱包与红包补偿任务

已注册钱包、红包两个独立Job，每5分钟通过domain Repository在chat主库分页扫描到期未受理和已受理未到账候选，每批扫描后有界并发调用wallet、red的单笔内部gRPC接口。扫描表达式 `0 */5 * * * *`、并发上限及执行预算在代码中使用具名常量，不添加YAML配置项；两个Job共享单实例并发配额。

调度器只读取业务ID和分页字段，不写资金状态；业务服务重新判断到期、重试时间和当前状态并执行退回事务。`job_records`不作为资金结果或分布式锁。过期监听、主动退还和补偿由业务服务共用按业务ID的Redis锁与MySQL事务防重；单项失败不能取消其他调用，预算耗尽保留续扫位置，并发完成顺序不改变分页顺序。完整统计写日志/指标，沿用现有Job接口和runner记录语义。具体分页、执行预算、失败汇总和验证见[实施方案](../../scripts/mysql/wallet_red_implementation.md)。当前参数：每批100条、两个Job共享4个RPC名额、单RPC5秒、单Job2分钟（每队列1分钟）。

## 验证

```sh
env -u GOROOT go test -race ./apps/scheduler/... ./domain/repo
git diff --check
```

测试通过替身控制记录存储、时钟和任务行为，覆盖状态转换、记录失败、panic、取消、防重入、调度停机和配置解析，不连接业务MySQL。
