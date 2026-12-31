# 本机开发环境

在仓库根目录执行 `sh scripts/dev/init.sh`：复用已有 Compose 项目 chatly02 中的 `chatly02-redis-1`、`chatly02-etcd-1`、`chatly02-kafka-1`，只为 swallow 创建独立 MySQL 8.0.36。脚本不删除容器、卷或现有数据，不管理 chatly02 其他服务。Docker Desktop 须已启动。

依赖地址与 `configs/*.yaml` 匹配：Redis `127.0.0.1:6379`、etcd `127.0.0.1:2379`、Kafka `127.0.0.1:9092` 均无认证。Kafka 仅新增缺少的 `CHAT_MSG`、`CHAT_MSG_STORE`、`CHAT_RELAY`、`CHAT_GROUP_MEMBER`、`CHAT_EVENT`、`CHAT_EVENT_RELAY`、`CHAT_MSG_FUNDING`，各 4 分区、单副本；不修改既有 Topic。共享依赖启动后应处于健康状态。

Redis 配置前缀统一为 `prefix: "sw:"`，建连/读/写超时分别为 `5s`、`3s`、`3s`。Kafka 配置按 `producer`、`consumer` 区分，`kafka_version: 4.0.0` 由 Sarama v1.62.0 客户端使用。旧 `swallow:` 前缀下的临时数据不迁移、不清空，原有 TTL 继续生效。

MySQL Compose 项目为 `swallow-dev`，容器为 `swallow-dev-mysql-1`，仅绑定 `127.0.0.1:3306`；开发账户 `swallow / swallow`，root 密码 `swallow-dev-root`。密码仅用于本机开发。初始化顺序由 Compose 挂载文件名决定：用户、会话、好友、群、列表、消息、补充关系表，再授予 chat、message 两个业务库权限并生成会话域和消息域共同 epoch，并导入 100001 个开发用户及首用户的十万好友和完整私聊关系。MySQL 服务端 `max_connections` 为 1000。configs 中 conversation、history 的最大/空闲连接数为 200/200，friend 为 50/50，三个服务的 `max_idle_time` 均为 60000 毫秒，以保留高峰连接并在连续空闲一分钟后回收。user、group、msg、msg_store 保持 50/30。连接池参数按最大连接数/空闲连接数表示，修改后观察连接复用和等待情况。已有容器可通过 root 执行 `SET PERSIST max_connections=1000` 生效，无需重建数据。应用连接池配置修改后需重启对应服务生效。数据保存在 `swallow-dev_mysql-data` 卷；仅在空卷第一次启动时执行 SQL，重启保留数据。当前最终结构见 [数据库说明](../mysql/README.md)，已有库不能重跑初始化脚本。

## 重建开发数据库

本次布局为 chat（用户、好友、群、会话、列表）和 message（消息、消息关系）。明确需要删除开发数据时执行：

```sh
python3 scripts/dev/reset.py
python3 scripts/dev/services.py start
```

reset.py 校验容器属于 swallow-dev，停止本机服务，删除 chat、message 及旧版 im_user/im_conversation/im_message，重建表、授权及共同 epoch，再导入 scripts/mysql/seed_dev.sql，并将本项目的 msg_store、group_member、relay、gateway-1 Kafka 消费组偏移移到各自 Topic 最新位置；失败时保持服务停止。该命令会永久删除这些开发库原有数据。首个账户 dev00001，手机号 +86 13000000001；最后一个手机号 13000100001；统一密码 12345678。首个账户拥有 100000 个双向好友及配套私聊。Redis 为共享实例，不清空；重建后的种子 UID 和会话 ID 从 100000 开始，数据 epoch 更新。客户端需重新登录，不再使用旧令牌。带 TTL 的旧 Redis key 按原期限过期。

gRPC 依赖集中在各应用的 `grpc` 对象内，例如 `grpc.user.service_name: user`、`grpc.user.timeout: 5s`。每个服务独立设置调用超时；relay 的群成员查询沿用 `10s`，其他示例为 `5s`。监听 IP/Port、服务注册身份及共享发现配置仍由所属应用管理。

## 服务启停

```sh
sh scripts/dev/init.sh                    # 初始化依赖、下载 Go 依赖、构建全部 14 个应用
python3 scripts/dev/services.py start     # 后台启动全部应用，已运行的跳过
python3 scripts/dev/services.py status    # 检查本脚本启动的进程
python3 scripts/dev/services.py stop      # SIGTERM 优雅停止应用，保留 Docker 依赖
python3 scripts/dev/services.py build     # 修改代码后重新构建；stop/start 使用新二进制
```

二进制、进程 PID、日志分别位于 `.tmp/dev/bin/`、`.tmp/dev/pids.json`、`.tmp/dev/logs/`。脚本使用仓库 `configs/*.yaml`，依赖地址或凭证变更需同步配置。status 验证进程身份，完整就绪检查还需检查日志、端口、etcd 注册和 Kafka 消费组；start 不自动重启崩溃进程。

服务端口：user 6800、msg 6801、conversation 6802、group 6803、friend 6804、history 6805、oss gRPC 6806；interfaces HTTP 8080、gateway WebSocket 8082（路径 `/ws`）、oss HTTP 8083。msg_store、relay 仅作为 Kafka 消费/生产服务，无监听端口。

## 验证

```sh
curl -f http://127.0.0.1:8080/healthz
docker exec chatly02-etcd-1 etcdctl get /swallow/services --prefix --keys-only
docker exec chatly02-kafka-1 /opt/kafka/bin/kafka-consumer-groups.sh --bootstrap-server localhost:9092 --describe --group msg_store --state
# relay、gateway-1 同样应为 Stable，且各一个成员。
env -u GOROOT go test ./apps/... ./domain/...
git diff --check
```

本机检查覆盖应用启动、7 项 gRPC 注册、HTTP 存活和三个 Kafka 消费组就绪，不代表完成消息全链路或真实长连接投递验证。业务集成入口为 `scripts/user/api_test.py`、`scripts/social/api_test.py`、`scripts/msg/api_test.py`。不要对共享 Redis 执行 FLUSHDB/FLUSHALL，不删除 chatly02 的数据，不对已有业务库执行重建 SQL。

100001 人种子库上可运行 `python3 scripts/dev/verify_large_group.py`：用首用户和第 2–10000 名用户建立一个持久化万人群，验证成员投影、不同角色权限、禁言、定向消息可见性、申请审批、移除与重邀及所有权转让。脚本会保留最终群和消息，输出 `GROUP_ID`；运行前检查容器属于 `swallow-dev` 且账户数为 100001。

成员异步管线统一使用CHAT_GROUP_MEMBER topic及group_member消费组。当前任务表为 group_member_batch，初始化结构见 schema_group.sql。

好友/群复用各自producer：系统提示指定CHAT_MSG，申请/成员通知指定CHAT_EVENT；group的默认Topic仍为CHAT_GROUP_MEMBER。事务提交后尝试发送通知，不新增发件箱表。

relay 的同一消费组订阅 CHAT_MSG_STORE、CHAT_EVENT；gateway 的同一消费组订阅 CHAT_RELAY、CHAT_EVENT_RELAY。多网关部署时每实例配置独立的 consumer.group_id。已有环境可按 init.sh 的 --create --if-not-exists 命令补建 CHAT_EVENT 和 CHAT_EVENT_RELAY，无需重建库表。

批量转发增加CHAT_MSG_FORWARD_TASK、CHAT_MSG_BATCH_FORWARD两个独立Topic，各4分区、max.message.bytes=3145728。init.sh只新建缺失Topic，不改变已有消息Topic；已存在的新Topic需部署方核对大小设置。msg消费者组msg-batch-forward订阅任务Topic，msg_store同时订阅CHAT_MSG和批量写入Topic。重建隔离开发库时reset.py同步推进这两个消费位置；无需新增或迁移业务表。

资金通知使用独立 `CHAT_MSG_FUNDING` topic，复用现有 `msg_store` 消费组，与 `CHAT_MSG`、`CHAT_MSG_BATCH_FORWARD` 一起订阅并按 topic 分派；不新增消费组。init.sh 只补建缺少的 topic，reset.py 在明确重建隔离开发数据时同时处理该 topic 的原消费组偏移。修改脚本不会自动操作已运行的 Kafka；部署时先补建 topic，再更新消费订阅。

资金应用wallet 6890、red 6891和单实例scheduler已加入services.py。空卷初始化加入wallet及job_records，已有卷不会自动升级；显式部署当前表结构，历史数据通过后续SQL补齐后再使用资金入口，详见[资金运行与验收](../wallet/readme.md)。不要通过reset.py升级需要保留的数据库。Redis过期监听需要运维显式启用Ex；应用与init.sh不修改共享Redis配置。
