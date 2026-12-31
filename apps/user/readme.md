# 用户服务

统一 AI 开发规则见根目录 [AGENTS.md](../../AGENTS.md)。

使用原生 gRPC 提供用户业务接口，通过 `pkg/common/xrpc` 和 etcd 注册、发现服务。依赖注入和启停使用 `go.uber.org/fx`（仓库为 github.com/uber-go/fx）。HTTP API 由 `apps/interfaces` 对外提供。

## 开发约定索引

以本项目目录结构为权威，代码风格尽量参考 `/Users/saeipi/Desktop/Git/saeipi/swift`。代码职责按目录划分：

- `cmd`、`di`、`client`。
- `internal/config`、`internal/server`、`internal/service`。
- `domain/po`、`domain/repo`、`domain/cache`。

优先复用 pkg/commands、pkg/common、pkg/conf、pkg/middleware、pkg/utils、pkg/xhttp，JSON 使用 Sonic。代码换行清晰，接口每个参数显式命名，避免过度抽象。生成代码通过 `sh scripts/proto/user.sh` 更新；调整业务行为时同步协议、相关文档和有意义的验证。

## 目录与职责

- `cmd`：解析启动参数，加载配置，启动 Fx 应用。
- `di`：组合 `pkg/common/xdi` 基础设施 Option，装配业务依赖并初始化雪花 ID 单例。
- `client`：原生 gRPC 客户端及网关调用凭证、超时。
- `internal/config`：配置结构及 YAML 加载；参数错误由使用方返回。
- `internal/server`：gRPC 服务、内部调用鉴权、注册与优雅停机。
- `internal/service`：业务编排，每个 gRPC API 对应一个 `svc_user_<api>.go` 文件。

数据库操作只在 domain 内执行。`domain/po`、`domain/repo` 每个文件对应一张表；模型包含 GORM 字段约束、JSON tag 和字段注释。账户、资料、配置、会话分别使用独立 Repository。service 显式开启、提交和回滚事务，将同一个 `tx *gorm.DB` 传给需要参与事务的 Repository 方法。

查询模型统一定义在 `pkg/proto/dto_user`，仅用于 Repository 按用途投影查询及结果传输。Repository 显式 `Select` 所需字段，公开查询 DTO 直接复用为 `Resp.Data`。PO 用于创建表记录，更新通过指定列执行，不对查询 DTO 调用 `Save`；资料、配置更新和设备撤销不再先读取整行。内部凭证查询 DTO 与公开资料模型分开。

MySQL、Redis 使用 `pkg/common/xmysql.NewClient`、`pkg/common/xredis.NewClient` 创建独立实例，由 Fx 注入和关闭。UID 由 MySQL 自增生成；其余雪花 ID 使用 `pkg/common/xsnowflake` 单例，初始化后直接调用生成方法；各实例的 `node` 必须不同。

## 运行

准备 MySQL 8.0、Redis、etcd，使用 `scripts/mysql/schema_user.sql` 和 `scripts/mysql/schema_wallet.sql` 初始化**空的开发数据库**。前者会重建用户表，已有数据的环境需使用审核后的迁移。

修改 `configs/user.yaml` 后运行：

```sh
go run ./apps/user/cmd -cfg configs/user.yaml
```

`ip`、`port` 分别配置监听 IP 和端口，注册端点使用同一地址；IP 应能被网关访问。网关与用户服务的 `namespace`、服务名和 `service_secret` 应一致。示例配置用于本机开发，内部 gRPC 通信应运行在受信任的网络中。

## 账户、资料与配置

注册在同一chat库事务中创建账户、资料、配置、登录会话、CNY钱包及wallet_security，全部成功后提交；任一步失败整体回滚。成功注册即保证钱包和支付安全记录存在，初始余额/冻结金额/版本为0、asset_type=1、支付密码为空。正常业务按该原子开户不变量检查，不在登录、查询或资金操作中补建。

账户标识统一使用 `account_id`，对应 `user_account.account_id`。精确搜索接受 `country_code + phone` 或 `account_id`，两种方式互斥，并遵守被搜索用户的隐私配置；接口不返回手机号、密码哈希等私有字段。

`UpdateReq`、`UpdateConfigReq` 使用 proto3 `optional` 生成指针字段：nil 不更新，非 nil 更新，包括允许范围内的零值。日期字段传空字符串可清空生日；账户 ID 仍须满足格式规则。请求绑定和字段规则由 HTTP 接入层的 Gin validator 执行，service 负责业务状态、资源归属、隐私及数据一致性。

账户、资料、配置不使用查询缓存，直接读取数据库。Redis 保存独立的会话授权状态，由 `domain/cache/cache_user_session.go` 封装写入和撤销；网关中间件直接读取，不能自动从数据库回填。资料详情通过 `errgroup` 并发读取独立表；后续添加查询缓存时需遵循根 README 的 singleflight 和延迟双删约定。

## 令牌与设备

- 客户端对原始密码的 UTF-8 字节计算一次 MD5，提交32位小写十六进制值。服务端直接保存至 password_hash，使用常量时间比较，不再做 bcrypt 或重复 MD5。AccessToken 由 `golang-jwt/jwt/v5` 签发为 HS256 JWT，携带 UID、会话 ID 和令牌版本。
- RefreshToken 使用 256 位随机值，数据库仅保存 SHA-256 摘要。
- API 鉴权只在网关 `pkg/middleware/auth.go` 执行。GET 验证 AccessToken 的签名、签发方和有效期，POST 还检查 JWT 对应的 Redis 会话版本和到期时间。
- 每用户、平台、设备共用一条会话；重新登录恢复原设备行并递增版本。
- gRPC 不重复执行 API 鉴权。UID、当前会话 ID、客户端 IP 等业务参数由网关明确写入 `*Req`，不从 context 获取。每个 API 返回对应的 `*Resp`，包含 code、msg、data。可预期的业务错误通过 Resp.Code/Msg 返回；基础设施、超时、取消等错误通过 gRPC error 返回。
- 所有会话写入先锁账户行。刷新在事务内比较旧摘要和版本后轮换，同一 RefreshToken 并发使用仅一次成功。会话版本更新或撤销后，旧 AccessToken 无法通过 POST 鉴权，GET 仍按其 JWT 有效期验证。
- 登出撤销当前会话；移除设备检查归属并撤销目标会话；修改或重置密码撤销全部会话。
- 注销账户在同一事务内软删账户、资料、配置并撤销全部会话。按既有 SQL，释放账户 ID，保留手机号占用。

Redis 会话状态按 UID 保存为 hash，field 为 session ID，value 为版本、有效期和平台，不包含令牌。登录、刷新在账户事务锁内发布新版本，登出、移除设备删除对应 field，改密和注销删除整个用户的授权状态。Redis 操作失败则数据库事务回滚；SQL 提交失败后已有会话可能需要刷新或重新登录，两种存储之间不声称具备原子事务。Redis 状态丢失时须通过刷新令牌或重新登录建立状态。

## 验证码

`domain/cache/cache_user_code.go` 封装全部验证码和限流操作。验证码按手机号、用途隔离，保存摘要，5 分钟过期，最多验证 5 次，成功后原子消费；同用途发送间隔 60 秒，每手机号每小时最多 10 次，每 IP 每小时最多 30 次。登录也有 IP 和账户维度限流。

`code.mode: development` 使用配置中的固定验证码，示例为 `666666`，不会发送短信。实际发送时设置 `code.mode: webhook`、HTTPS `endpoint` 和 `secret`。发送器向短信适配服务 POST Sonic JSON：

```json
{"country_code":"+86","phone":"13800000000","purpose":"sign_up","code":"666666","expires_in":300}
```

请求使用 `Authorization: Bearer <code.secret>`；2xx 表示发送成功，超时或失败返回服务错误并撤销本次验证码。生产配置需更换开发密钥并接入实际短信渠道。

## Protobuf 与验证

协议位于 `pkg/proto/pb_user/user.proto`。`binding` 注释会在生成时转为 Go tag，生成命令：

```sh
sh scripts/proto/user.sh
go test ./apps/user/... ./apps/interfaces/... ./domain/... ./pkg/common/xjwt ./pkg/common/xgin ./pkg/middleware
```

端到端测试使用真实 MySQL、Redis、etcd 和两个服务进程，启动说明见 `apps/interfaces/readme.md`。

## 事务和错误处理

普通查询、单表配置更新、仅修改资料或仅修改账户 ID 不显式开启事务。普通方法只接收 `ctx` 和业务参数；需要一致性保证的操作使用单独的 `*Tx` 方法，固定接收 `(ctx, tx, 业务参数...)`。方法直接使用传入的 tx，不从 context 或全局状态获取事务，不使用可变事务参数。`pkg/common/xmysql` 提供开启、提交和回滚的基础操作，生命周期在每个业务 API 中展开；service 不持有 UnitOfWork。

每个 API 在具体失败点分别处理业务错误和基础设施故障，没有统一的 `businessError` 或 `businessResult` 映射。业务错误写入该方法的 Resp.Code/Msg，基础设施故障返回包含具体操作的 gRPC error。

## WebSocket 连接凭证

`IssueWsToken` 接收由 HTTP 网关注入的 UID 和平台，使用 `xjwt.WsTokenManager` 的 AES-128-GCM 加密身份与过期时间。返回 `WsToken.token/expire/uid/platform`；expire 为 Unix 秒，固定一小时。`ws_token.key` 与 gateway 相同，必须恰好16字节，构造时校验且不输出密钥。通过 `xdi.WsTokens` 注入，不写 Redis、不访问会话 Repository；HTTP 接口本身继续由 JWT 中间件鉴权。已签发的 WS 凭证在有效期内独立有效，退出/改密的 HTTP 会话撤销不撤销此无状态凭证。

注册、登录、修改密码（含 old_password）、验证码重置和注销统一使用 MD5 协议。HTTP 层验证32位小写十六进制；原始密码8～72字节由前端验证。存量 bcrypt 不能直接转换为原密码 MD5，需通过验证码重置等经授权流程更新；不对旧哈希再取 MD5，不批量替换未知密码。原有 varchar(255) 字段保持，兼容保留未迁移记录。

内部 SenderDisplay RPC 为 msg 提供发送者 UID、昵称和头像，按 UID 使用 Redis 缓存，无 HTTP 路由。

`GET /open/user/app_config` 通过 AppConfig RPC 返回公开配置。只下发 `configs/user.yaml` 的 `app_config` 对象中明确声明的地址，不需要登录，不返回内部服务配置。

## 资料隐私边界

GET /api/user/detail 只返回可信UID本人的详情；target_uid仅允许省略或等于本人，其他用户返回1403。搜索只返回uid、account_id、nickname、bio、gender、birth_date、city_id、avatar_small及is_friend、blocked、blocked_by。blocked表示本人拉黑目标，blocked_by表示目标拉黑本人。搜索遵守原精确匹配和隐私开关，通过独立PublicProfile投影读取公开字段，不将完整UserProfile裁剪后输出。用户服务只为搜索展示读取friend/user_block，不编排关系变更。
