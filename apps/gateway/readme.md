# 长连接网关

运行 `go run ./apps/gateway/cmd -cfg configs/gateway.yaml`，需要 Kafka 及与 user 一致的 AES 密钥。
`di.NewApp` 装配 `internal/ws` 长连接服务、消息投递器和 `CHAT_RELAY`、`CHAT_EVENT_RELAY` 消费者。
每个实例的 `consumer.group_id` 必须稳定且唯一，才能各自收到全量消息；同组只会分摊分区。
不消费 `CHAT_MSG_STORE`，不查询群成员或业务数据库。

## 接收范围与消息格式

消费者校验 Topic、消息身份和会话分区键，并按以下顺序确定接收集合：

1. `MQMessage.target_uids` 非空时仅使用该目标名单，忽略 `MQRelay.member_bitmap`，不会退回公开广播。
2. 目标名单为空时，解码 `MQRelay.member_bitmap` 的 roaring64 标准 bytes。
3. 两种路径都过滤 UID 0，并排除 `excluded_uids` 中的正数 UID。目标名单中的负数 UID 也忽略。

relay 必须在发布目标名单前完成可见范围校验，不能用任意白名单扩大消息可见性。
成员 bitmap 在解码前校验头部和数量，解码后校验结构；损坏消息返回错误，不确认消费成功。

投递器使用 Sonic 将 **`MQMessage.msg` 序列化一次**为 JSON `[]byte`，不会把 MQ 外层协议发给客户端。
定向消息只查询目标用户的平台 1～5；bitmap 群消息使用 `Contains` 匹配本机在线连接，
不展开完整群成员数组。所有接收连接共享同一个不可变载荷及延迟构建的 WebSocket 文本帧。

离线用户自动跳过。在线连接队列繁忙或超限导致部分消息未入队时，投递返回错误，
消费者不确认该消息并通过 Fx 请求退出，由服务管理器重启后重试。消息可能部分入队后再重投，
定向广播只携带目标名单，公开广播携带成员快照。两种接收格式互斥。

这是至少一次投递；当前服务不实现消息去重或旧版本抑制，客户端应按消息 ID 和版本处理重复、旧消息。
Broker ACK、成功入队均不代表客户端收到或已读；离线历史消息由历史消息接口补拉。

## 接入与生命周期

监听地址由 `websocket.ip` 和 `websocket.port` 组合，WebSocket 路径是 `/ws`。
服务复用 `middleware.WsAuth`：query `token` 由 user 的 `POST /api/user/issue_ws_token` 签发，使用 AES-128-GCM 加密 UID、平台和过期时间，有效期一小时。网关解密并检查认证标签、UID、平台1～5及到期时间，身份只取解密结果，不信任 query 的 uid/platform。user 和 gateway 的 `ws_token.key` 须一致且恰好16字节；密钥只在服务端。使用随机 nonce 与认证附加数据 `chatly.ws.v1`，base64url 编码 nonce + 密文 + GCM 标签。返回的 `expire` 为 Unix 秒。

WebSocket 鉴权不连接 Redis，不读写 TOKEN:USER，不接受旧 Redis token 或 API access token。WS token 为无状态凭证，在一小时内独立有效；HTTP 登出或改密不使其提前失效，已建立连接也不会因 token 到期主动断开，过期时间用于握手检查。Chatly 在到期前换证重连。
握手继续使用 Gorilla 默认 Origin 校验；心跳、会话替换和发送队列说明见
WebSocket 组件位于 `internal/ws`。客户端 JSON 业务输入当前无处理器，不能通过此连接发起消息发送；
普通消息通过已有 HTTP API 发送，长连接承担下行投递和心跳。

Fx 构造时校验 AES 密钥，启动顺序是 WebSocket 监听、MQ 消费。监听失败直接启动失败；运行时 HTTP 或消费者异常会请求 Fx 退出。
停服先关闭消费者并等待退出，再关闭连接与受管任务。Fx 统一管理进程信号，
不调用组件的独立运行入口 `Server.Run()`。

## 验证

```sh
env -u GOROOT go test -race ./apps/gateway/... ./apps/relay/...
git diff --check
```

本地回环测试覆盖 MQ 解码到 JSON 下发、目标名单优先级、排除名单、平台 1～5、共享载荷、队列背压及监听启停。
测试不依赖真实 Redis 或 Kafka；跨进程令牌签发、Broker 消费重试和生产容量仍需部署环境验证。

`Message.body` 为 Protobuf bytes；Sonic 输出的消息 JSON 中该字段为 Base64，空字节可为 null，客户端解码后读取当前 UTF-8 JSON 正文。

## 事件接收

`consumer` 的同一消费组订阅 `CHAT_RELAY`、`CHAT_EVENT_RELAY`，按Topic分发。每个网关实例使用不同且稳定的消费组（示例 `gateway-1`），保证各实例都收到消息和事件。

只向 `target_uids` 指定用户的本机在线平台1～5投递；重复UID只投递一次，离线用户跳过。WebSocket 文本帧为 `pb_event.Event` 的 JSON：`event_id` 为十进制字符串，`event_type` 为枚举数值，`body` 为对应正文 Protobuf 字节的 Base64；MQ 接收人名单不下发。客户端以 `event_type` 识别事件，以 `event_id` 去重。网关不执行事件中的业务操作，不保存离线事件。

订阅两个Topic的消费组在监听成功后启动，停服先关闭消费组再关闭连接；启动失败反向清理，消费异常请求 Fx 退出。空接收名单、非法UID、损坏信封及分区键不匹配返回错误；队列部分拒绝也返回错误，重试可能重复投递。
