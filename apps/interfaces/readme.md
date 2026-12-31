# IM API 清单

统一 AI 开发规则见根目录 [AGENTS.md](../../AGENTS.md)。

已实现用户、消息、消息记录、好友、群管理与会话API。

## 开发约定与目录索引

以本项目实际目录为权威，代码风格尽量参考 `/Users/saeipi/Desktop/Git/saeipi/swift`。HTTP网关调用user、msg、history、friend和group服务；conversation提供消息链路所需的基础权限查询，msg_store负责Kafka消费落库。会话API通过ConversationService提供。

- `cmd`：程序入口；`di`：Fx 装配，复用 pkg/common/xdi。
- `internal/config`：简化配置解析；`internal/server`：Gin 服务及生命周期。
- `internal/router`：分组、鉴权及业务路由；`internal/ctrl/ctrl_user`：一 API 一文件的 HTTP 适配。
- 网关只提供 HTTP API，经原生 gRPC + xrpc 调用用户服务，不新增网关 gRPC 服务，不使用旧 gRPC 封装。
- MySQL、Redis 通过依赖注入管理，网关不引入用户 Repository；JWT 中间件可直接使用注入的 xredis.Client，其他数据操作遵守 `domain` 边界。
- JSON 使用 Sonic，协议统一 pkg/proto/pb_user；查询 DTO 仅定义在 pkg/proto/dto_user，业务响应至少包含 code、msg，数据放在 Data。
- 优先复用 pkg/commands、pkg/common、pkg/conf、pkg/middleware、pkg/utils、pkg/xhttp；方法参数含义明确，代码清晰换行，不引入不必要的抽象。
- 新增或修改 API 时同步协议、生成代码、Controller、路由、文档和相应验证；生成文件通过 `sh scripts/proto/user.sh` 更新，不手工修改。

## 已实现的 HTTP 用户 API

网关使用 Gin。`router_api.go` 定义 open/api 分组及鉴权；`router_user.go` 定义用户公开路由和需鉴权路由。Controller 每个 API 一个文件，经 Fx 注入 `apps/user/client` 调用用户服务。`api` 路由分组统一挂载 `pkg/middleware/auth.go` 的 `JwtAuth(redisClient, tokens)`。GET 只校验 JWT。POST 还按 JWT 内的 UID 和会话 ID 在 Redis 校验登录会话的版本及有效期，客户端沿用同一个 Authorization 请求头即可。已撤销会话的 JWT 在自身到期前仍可通过 GET 鉴权，业务权限仍由对应服务校验。

所有 POST 请求使用 JSON，GET 使用 query 参数。`/api/user/*` 需要请求头 `Authorization: Bearer <access_token>`，Cookie、请求体或 query 中的令牌不作为身份凭证。中间件验证通过后，Controller 把 UID、当前会话 ID 和客户端 IP 等参数明确写入 gRPC `*Req`；这些字段不从 HTTP 输入绑定。gRPC 业务层不重复执行 API 鉴权。

| 方法 | 路径 | 参数 |
| --- | --- | --- |
| GET | `/open/user/app_config` | 无参数、无需登录。返回 `data` 配置对象，含 `resource_url` 和 `api_url` |
| POST | `/open/user/sign_up` | `country_code`, `phone`, `code`, `password`, `device_id`, `platform`；可选 `nickname`, `device_name`, `app_ver` |
| POST | `/open/user/sign_in` | `country_code` + `phone` 或 `account_id`；`password`, `device_id`, `platform`；可选 `device_name`, `app_ver` |
| POST | `/open/user/send_code` | `country_code`, `phone`, `purpose`（`sign_up` / `reset_password`） |
| POST | `/open/user/reset_password` | `country_code`, `phone`, `code`, `password` |
| POST | `/open/user/refresh_token` | `refresh_token` |
| POST | `/api/user/sign_out` | `{}` |
| POST | `/api/user/update_password` | `old_password`, `password` |
| POST | `/api/user/delete` | `password` |
| POST | `/api/user/update` | 可选 `account_id`, `nickname`, `bio`, `first_name`, `last_name`, `gender`, `birth_date`, `city_id`, `timezone`, `avatar_small`, `avatar_medium`, `avatar_large` |
| GET | `/api/user/detail` | 可选 `target_uid`，默认当前用户 |
| GET | `/api/user/search` | `country_code` + `phone` 或 `account_id`，互斥且精确匹配 |
| GET | `/api/user/config` | 无 |
| POST | `/api/user/update_config` | 可选 `friend_policy`, `allow_phone_search`, `allow_account_id_search`, `notify_enabled`, `notify_preview` |
| GET | `/api/user/device_list` | 无 |
| POST | `/api/user/remove_device` | `session_id` |

`uid`、`session_id` 在 JSON 中使用十进制字符串，避免 JavaScript 精度损失；时间戳单位为毫秒。平台使用项目已有枚举：1 iOS、2 Android、3 macOS、4 Windows、5 Web。国家码包含 `+`，手机号为不包含国家码和本地拨号前缀的规范化数字字符串。账户 ID 为 5～32 位，字母开头，后续允许字母、数字和下划线。原始密码为 8～72 UTF-8 字节，由客户端校验并计算一次 MD5；HTTP 的 password、old_password 字段为32位小写十六进制 MD5。

更新字段使用指针语义：省略或传 null 不更新；显式传 `false`、`0`、空字符串会按字段规则更新。`birth_date` 格式为 `YYYY-MM-DD`，空字符串清空；`friend_policy` 为 0/1/2，其他配置字段为布尔值。

HTTP 参数通过 `ShouldBind*` 和 Gin validator 校验，JSON 绑定及响应使用 Sonic，不依赖 Gin 的构建标签。各 Controller 调用 `pkg/xhttp.WriteResponse` 转换 RPC 结果。沿用 `pkg/xhttp` 响应结构，业务响应使用 HTTP 200，以 `code` 判断结果：

```json
{"code":0,"msg":"success","data":{}}
```

常用错误码：401 身份失效，1404 用户或设备不存在，1409 手机号或账户 ID 冲突，1429 限流，1702 参数或验证码错误，1709 服务不可用。注册、登录、刷新返回 `access_token`、`refresh_token`、`access_expires_ts`、`refresh_expires_ts`、`uid`、`session_id`。

## 已实现的消息 API

以下路径均属于JWT鉴权的 `/api/msg` 分组，通过MsgService原生gRPC调用msg。八个接口均使用POST JSON；msg在校验时通过domain读取DB+Redis。所有写操作以Kafka确认作为已接收，异步最终结果由gateway下发。不会在发送响应中提前分配msg_seq。

| 方法 | 路径 | 参数 |
| --- | --- | --- |
| POST | `/api/msg/send` | `conv_type`, `conv_id`, `cli_msg_id`（UUID）, `msg_type`, `body`（正文JSON字符串）；可选 `root_seq`, `reply_seq`, `sent_ts`, `visible_uids` |
| POST | `/api/msg/mark_read` | `conv_type`, `conv_id`, `request_uuid`（UUID）, `read_seq` |
| POST | `/api/msg/recall` | `conv_type`, `conv_id`, `msg_seq`, `request_uuid` |
| POST | `/api/msg/update` | `conv_type`, `conv_id`, `msg_seq`, `request_uuid`, `expected_change_seq`, `body`；仅普通文本 |
| POST | `/api/msg/delete` | `conv_type`, `conv_id`, `msg_seq`, `request_uuid`；仅对本人隐藏 |
| POST | `/api/msg/pin` | `conv_type`, `conv_id`, `msg_seq`, `request_uuid` |
| POST | `/api/msg/unpin` | `conv_type`, `conv_id`, `msg_seq`, `request_uuid` |
| POST | `/api/msg/forward` | `conv_type`, `conv_id`, `cli_msg_id`, `items`（每项包含 `conv_type/conv_id/msg_seq/srv_msg_id`）；可选 `title` |

ID/SEQ单值JSON使用十进制字符串，UID数组为整数数组；请求不接受身份字段。写接口Data为 `request_uuid` 与 `accepted`；确认超时结果未知，重试沿用原UUID。同UUID不同载荷返回2409，业务拒绝还可能通过MQ异步反馈。未传visible_uids时为会话公开消息，白名单隐含发送者。接收范围由gateway按权限收窄，转发不授予原文访问权。

启动friend、group、msg_store、msg后再启动网关。配置见configs下对应YAML；消息链路测试执行 `python3 scripts/msg/api_test.py`，仅操作隔离临时容器。gateway长连接下发不在本次实现范围。

## 已实现的消息记录 API

以下接口均为 JWT 保护的 GET query，通过 `apps/history/client` 调用 HistoryService。`uid` 由网关注入，客户端不能覆盖；`conv_type`（1/2/3）与 `conv_id` 必填。

| 路径 | 其他参数 | 返回 Data |
| --- | --- | --- |
| `/api/history/list` | `seq`（排他游标，默认0）、`direction`（backward/forward，默认backward）、`limit`、`include_peer_read`（默认false） | `items`、`next_seq`、`has_more`、可选私聊`peer_read_seq` |
| `/api/history/pinned_list` | `before_id`（排他置顶ID，默认0）、`limit` | `items`（pin_id、pinned_ts、message）、`next_id`、`has_more` |
| `/api/history/reader_list` | `msg_seq`（必填）、`after_uid`（排他UID，默认0）、`limit` | `items`（UID、已读水位、昵称、三种头像、本人好友备注）、`next_uid`、`has_more` |

limit默认20，最大100。历史按SEQ排序，置顶按pin_id倒序，已读成员按UID正序。每页最多扫描200个候选；过滤后可能为空或少于limit，仍须根据has_more使用返回游标继续。ID/SEQ JSON为十进制字符串，时间为毫秒。读取实时核对成员、历史边界、撤回、个人删除和白名单；已读成员只展示仍有权查看该消息的有效成员。资料已注销时保留UID与已读水位，资料为空；非好友备注为空。

配置新增 `grpc.history.service_name: history`；history 的配置与入口见 `configs/history.yaml`、`apps/history/cmd`。清空自身消息记录由conversation服务提供。

## 已实现的好友与群API

已实现好友13项与群29项路由，全部位于JWT保护的api分组。查询GET，其余POST；Controller每API一文件，通过friend/group原生gRPC客户端调用。群聊 @ 候选使用 `GET /api/group/member_search?conv_id=...&keyword=...`，空词或匹配结果最多返回20名有效成员和 `can_mention_all`。配置新增grpc.friend.service_name/grpc.group.service_name，两个业务服务均配置Redis查询缓存与grpc.user.service_name；group通过 grpc.history.service_name 指定的 history 服务获取入群历史边界。接口参数、权限、版本同步与延迟双删语义以对应协议和服务实现为准。真实服务验证使用 `scripts/social/api_test.py`。

## 启动与测试

先按 `apps/user/readme.md` 启动用户服务，修改 `configs/interfaces.yaml` 后运行。两个服务的 Redis 地址、username、password、db、prefix 及令牌 secret、issuer 应保持一致：

```sh
go run ./apps/interfaces/cmd -cfg configs/interfaces.yaml
```

网关默认监听 `127.0.0.1:8080`，`GET /healthz` 检查 HTTP 进程存活。`trusted_proxies` 默认空，仅按显式配置的受信任代理解析客户端 IP。

端到端测试使用独立、临时存储的 MySQL 容器，Redis/etcd 默认连接本机 6379/2379 并使用随机命名空间。测试会编译、启动并停止两个真实服务，覆盖上述 15 个 API、部分更新、刷新并发、权限、唯一性、隐私、会话撤销、验证码限流与重放。

```sh
docker compose -p swallow-user-test -f scripts/mysql/docker-compose.user-test.yaml up -d --wait
docker compose -p swallow-user-test -f scripts/mysql/docker-compose.user-test.yaml exec -T mysql mysql -uroot -pswallow-test < scripts/mysql/schema_user.sql
# 同一隔离测试库还需部署注册开户表：
docker compose -p swallow-user-test -f scripts/mysql/docker-compose.user-test.yaml exec -T mysql mysql -uroot -pswallow-test < scripts/mysql/schema_wallet.sql
# 搜索结果关系状态需要好友和黑名单表：
docker compose -p swallow-user-test -f scripts/mysql/docker-compose.user-test.yaml exec -T mysql mysql -uroot -pswallow-test < scripts/mysql/schema_friend.sql
python3 scripts/user/api_test.py
docker compose -p swallow-user-test -f scripts/mysql/docker-compose.user-test.yaml down
```

仅向上述测试容器执行初始化命令。开发示例配置使用固定验证码，不会发送真实短信；实际发送需配置 user 服务的短信 webhook。

## 完整服务规划


## 用户

```text
# 公开应用配置
open/user/app_config
# 注册
open/user/sign_up
# 登录
open/user/sign_in
# 发送验证码
open/user/send_code
# 重置密码
open/user/reset_password
# 刷新令牌
open/user/refresh_token
# 登出
api/user/sign_out
# 修改密码
api/user/update_password
# 注销账号
api/user/delete
# 编辑用户信息
api/user/update
# 查询用户详情
api/user/detail
# 搜索用户（按 country_code + phone 或 account_id 精确匹配）
api/user/search
# 查询用户配置
api/user/config
# 编辑用户配置
api/user/update_config
# 查询登录设备
api/user/device_list
# 移除登录设备
api/user/remove_device
```

## 好友

```text
# 申请添加好友
api/friend/send_request
# 查询好友申请列表
api/friend/request_list
# 同意好友申请
api/friend/accept_request
# 拒绝好友申请
api/friend/reject_request
# 删除好友
api/friend/delete
# 查询好友列表（支持全量及增量同步）
api/friend/list
# 查询好友详情
api/friend/detail
# 编辑好友备注
api/friend/update_remark
# 查询好友关系
api/friend/relation
# 添加好友到黑名单
api/friend/block
# 从黑名单移除好友
api/friend/unblock
# 查询好友黑名单
api/friend/blocked_list
```

## 群

```text
# 创建群
api/group/create
# 编辑群信息
api/group/update
# 查询群详情
api/group/detail
# 查询群列表（支持全量及增量同步）
api/group/list
# 搜索群
api/group/search
# 申请加入群
api/group/send_request
# 查询入群申请列表
api/group/request_list
# 同意入群申请
api/group/accept_request
# 拒绝入群申请
api/group/reject_request
# 添加群成员
api/group/add_member
# 移除群成员
api/group/remove_member
# 查询群成员列表（用于群成员列表展示）
api/group/member_list
# 查询指定群成员详情
api/group/member_detail
# 查询自身群成员信息
api/group/self_detail
# 编辑自身群昵称
api/group/update_nickname
# 添加群管理员
api/group/add_admin
# 移除群管理员
api/group/remove_admin
# 转让群主
api/group/transfer_ownership
# 禁言群成员
api/group/mute_member
# 解除群成员禁言
api/group/unmute_member
# 开启全员禁言
api/group/mute_all
# 关闭全员禁言
api/group/unmute_all
# 查询群公告
api/group/notice
# 编辑群公告
api/group/update_notice
# 查询群配置
api/group/config
# 编辑群配置
api/group/update_config
# 退出群
api/group/leave
# 解散群
api/group/dissolve
```

## 会话（私聊、群聊）

```text
# 排序分页或按ID查询详情
POST api/conversation/list
POST api/conversation/details
# 分页发现变化会话ID
GET api/conversation/sync
# 置顶会话
api/conversation/pin
# 取消会话置顶
api/conversation/unpin
# 开启会话免打扰
api/conversation/mute
# 关闭会话免打扰
api/conversation/unmute
# 标记会话未读
api/conversation/mark_unread
# 查询未读消息总数
api/conversation/unread_count
# 清空自身消息记录
api/conversation/clear
```

## 消息（私聊、群聊）

```text
# 发送消息
api/msg/send
# 标记消息已读
api/msg/mark_read
# 撤回消息
api/msg/recall
# 编辑消息
api/msg/update
# 删除消息
api/msg/delete
# 置顶消息
api/msg/pin
# 取消消息置顶
api/msg/unpin
# 转发消息
api/msg/forward
```

## 消息记录（私聊、群聊）

```text
# 查询历史消息（按 seq、查询方向和 limit 分页）
api/history/list
# 查询置顶消息列表
api/history/pinned_list
# 查询消息已读成员(包括用户id、头像、昵称、备注)
api/history/reader_list
```

消息请求conv_type为必填：1私聊（含收藏消息）、2群聊、3频道。msg直连相应friend/group gRPC，服务端与真实会话核对类型；错误类型不会回退至其他服务。


## 已实现的会话API

JWT保护的/api/conversation分组：POST list、details、pin、unpin、mute、unmute、mark_unread、clear，GET sync、unread_count。设置操作的POST参数为conv_type与conv_id；list参数为cursor、limit（默认20，最大500）及recent_first。recent_first按最新活动降序返回，latest_cursor供后续默认模式正向发现新活动，置顶和按ID合并由客户端处理。默认模式返回next_cursor/has_more；sync的分页游标独立，失效返回3409。免打扰永久开启，手动未读独立于消息未读条数；clear仅推进本人历史水位。完整语义、启动依赖和性能边界见[会话服务](../conversation/readme.md)。配置新增grpc.conversation.service_name。

## 临时资源上传 API

网关通过原生 gRPC 调用 OSS，配置 `grpc.oss.service_name: oss`，先启动 `apps/oss`。JWT 保护的 `POST /api/oss/upload_file`、`upload_image`、`upload_avatar` 使用 multipart/form-data，每次一个 file 字段，上限分别为 20/10/5 MiB，是上述 POST JSON 约定的上传例外。`GET /api/oss/resolve?resource_id=...` 解析资源 ID 为公开 URL。上传结果返回 UUID 资源 ID、URL、原始文件名、大小、类型与图片宽高。

公开 URL 由 OSS 独立 HTTP 服务提供，无需登录。Chatly 的聊天附件、个人头像、群头像均保存 resource_id，展示时与 resource_url 拼接；不自动发送消息或更新资料。配置、curl 示例及临时存储限制见 [OSS 说明](../oss/readme.md)，HTTP 适配位于 `internal/ctrl/ctrl_oss`。

## Web 客户端配套入口

- `POST /api/user/issue_ws_token`：JWT 保护的 JSON 接口，请求体 `{}`。Controller 从中间件注入 UID、平台，经 user RPC 签发 AES-128-GCM 连接凭证。Data 包含 `token`、`expire`（Unix 秒，签发后一小时）、`uid`、`platform`。不能用请求体覆盖身份。HTTP access token 不作为 WS 凭证；gateway 解密校验，不查询 Redis。user/gateway 的 `ws_token.key` 必须一致且为16字节。
- `POST /api/friend/open_conversation`：请求 `target_uid`，返回 `data.conv_id`。双方须为有效好友；首次创建唯一私聊、两条成员及个人会话投影，更新好友会话关联及列表版本。后续调用复用，处理双方并发首次打开的唯一键间隙锁冲突；不更改原有加好友时不强制创建会话的行为。事务内查询实时，写入配套 friend scope 延迟双删。

Web 应用运行与 API 功能入口见 [chatly](../../chatly/readme.md)。

异步建群：api/group/create最多接收10000个受邀UID，返回data.conversation及queued_member_count。后台MQ分批执行，失败批次不阻断后续批次。群主通过GET api/group/member_task_status（conv_id 或 conv_id 加 task_id）查询pending_count/succeeded_count/failed_count及failed_member_uids。受理不等于全部成员已加入；表及部署说明见group模块。

追加成员api/group/add_member最多接收10000个唯一UID，返回task_id及queued_member_count后由MQ每500人处理，失败批次不阻断后续。通用进度GET api/group/member_task_status接受conv_id及可选task_id；群主可查全群，其他有效成员只可查本人任务。

申请通知列表：好友request_list新增pending；群request_list新增sent、pending，conv_id可为0以汇总。sent=true仅返回本人发出的入群申请，否则只返回有权审批的群；pending=true只返回未过期的待处理申请。公开身份仍由接入层注入。

消息同步新增GET /api/history/sync、POST /api/history/batch_get、GET /api/history/result。List最新首页返回同步基线，普通List分页返回covered_range/next_cursor/position。八个/api/msg写接口新增必填expected_server_epoch。公开契约见pb_history/history.proto及pb_msg/msg.proto。

## 消息批量转发

`POST /api/msg/batch_forward`（JWT、POST会话校验）请求字段为request_uuid、expected_server_epoch、targets_gzip、items、mode及可选title。targets_gzip是`[{"conv_type":1,"conv_ids":["123","456"]},{"conv_type":2,"conv_ids":["789"]}]`的gzip数据经标准Base64编码，支持类型1/2/3；最多100000项，服务端去重。压缩/解压上限分别2/8MiB。items为1～100条ForwardItem，仅包含conv_id和srv_msg_id，服务端定位后验证。

Data为request_uuid、accepted、target_count。受理只表示任务进入MQ，后台每500个批量校验权限，合法目标交msg_store批量发号及事务写库。允许失败批次，不保存额外表或Redis进度。重试保持原UUID及完整载荷；目标消息由现有forward回执去重。末批处理结束后，WebSocket事件403通知本人同步会话列表；本人不接收各目标消息正文。通知表示任务结束，不承诺全成功或送达。

批量转发POST /api/msg/batch_forward新增必填mode（1逐条、2合并），items为1至100条有序源引用。仅提交源定位；正文由服务端读取，逐条模式正文快照合计最多512KiB；targets_gzip上限100000目标，其余受理及部分失败语义不变。

历史RPC接收上限64MiB，覆盖最多100条较大合并卡片；会话列表的合并预览不携带整份快照，详情从历史消息接口读取。

## 钱包与红包

HTTP模块已接入wallet/red原生gRPC。GET：wallet/detail、security、transfer_detail、result、flow_list、transfer_list、recharge_list、withdrawal_list，red/detail、result、sent_list、received_list。POST：wallet/set_pay_password、change_pay_password、recharge、withdraw、transfer、receive_transfer、return_transfer，red/send、claim；统一加/api/前缀。内部ProcessTransferReturn/ProcessEnvelopeReturn不注册HTTP路由。

UID及session_id仅由网关注入，不接受请求覆盖。金额为CNY分的十进制字符串；创建操作request_id为小写规范UUID，未知结果继续查原键或按原键重试。私聊转账只提交conv_id、conv_type、amount、remark、pay_password及request_id，对端由wallet通过实时权限数据确定，不要求重复提交receiver_uid。支付密码不记录日志。接口明细以pb_wallet/pb_red proto和生成的Chatly contracts为准，验证见[scripts/wallet](../../scripts/wallet/readme.md)。

新增认证GET /api/group/card?conv_id=...，返回有限名片资料、本人角色及加入提示。它不开放成员、公告、设置或消息读取权限，申请和管理仍使用原API。
