# 多角色功能与长时测试记录（2026-12-15 开始）

状态：completed。累计持续回归 120.31 分钟，179 轮，176 轮通过、3 轮失败；停止排查期间不计入累计时长。开始时间（UTC）：2026-12-15T13:16:36.094477+00:00；结束时间（UTC）：2026-12-15T15:21:46.210741+00:00。

初始工作区干净，11个开发服务及Vite客户端已运行，保留现有数据。每轮通过真实客户端组件/Store调用真实HTTP、gRPC、Kafka与MySQL，使用10个新临时账号，完成后解散群并注销账号。happy-dom只模拟布局，不模拟业务API。

| 维度 | 实际验证 |
| --- | --- |
| 当前路由 | 82个注册入口，成功覆盖82个；同时逐路由验证77个私有入口无凭证拒绝、5个公开入口空参数拒绝 |
| 角色与关系 | 群主、管理员权限0/4/8/16/32/63、普通成员、非成员、被移除/重新入群成员；10人45对好友、拉黑/解除、隐私与三种申请策略 |
| 历史与可见性 | 历史开关、后入群、移除/重入、公开/限定可见；管理员权限不扩大正文可见范围；历史/置顶/已读成员/引用/转发/编辑入口共同验证 |
| 未读与消息操作 | 会话详情及全局未读总数；排除本人、非目标成员、删除和撤回；部分已读、清空后新消息；删除后再撤回不恢复可见性 |
| 并发与分页 | 25个UUID各并发提交两次只存25条；换载荷及旧编辑版本返回2409；每页7条跨页无重复遗漏；51个群搜索分页；50并发令牌刷新 |
| 真实WS | 四角色公开/定向投递、非成员隔离、离线历史补齐、重新连接和已读收敛、移除后新消息不再下发 |
| 消息类型 | 图片/语音/视频/文件/名片/位置/链接的真实资源上传、下载字节、持久化、WS和未读增量；@、文本与转发由组件矩阵覆盖 |
| 故障与大群 | 独立tmpfs数据库：万人邀请、并发增删、容量竞争、重复MQ、重启恢复、500人批次失败而后续9500人成功、事务回滚与进度权限 |
| 账号安全 | 独立用户集成：验证码限流/重放、刷新CAS、设备归属/撤销/恢复、登出改密/注销和隐私唯一性 |
| 消息落库 | 完全隔离7进程链路：8个写API、身份防覆盖、消费落库、定向负基线、编辑冲突、撤回清除正文、个人删除、outbox及11个事件解码 |
| 浏览器 | Chrome实际挂载组件：10001会话、仅10个DOM行、搜索1条及清除恢复；已观察实时连接状态 |

长连接：真实ChatConnection与ChatStore持续运行，状态 finished，已运行 3923 秒，接收 71 条消息，建立 2 次连接、取得 2 次WS凭证、HTTP刷新 1 次。测试要求运行65分钟并跨过一小时WS续签与access-token期限，每次接收均断言精确未读。

发现并修复：第66轮注册遇到服务不可用，日志明确是user_account主键重复。临时QA user复用开发user的Snowflake节点1，并发生成相同ID。ui-integration.py改用预留节点1023并持有排他锁，重启临时服务后复测；第二份并发脚本被明确拒绝。失败日志保留在 .tmp/qa-two-hour/round-066.log。

第二项修复：第141轮在消息突发时，未读投影连续版本变化，原有三次立即重读耗尽并返回1709。先尝试20/40ms退避，专门复现仍能触发列表冲突；最终列表详情、排序和总未读统一使用最多六次、20ms指数退避，累计等待上限620ms，等待支持取消，仍保持源版本校验和成功后才累加。已通过隔离MySQL及race回归，并通过50轮专门复现：1250条消息重复提交、并发列表/总未读、精确计数及WS均通过。

客户端开发服务器重启后，真实消息流程、多角色媒体及50轮媒体/并发组合均再次通过；限定消息撤回事件不投递给非目标成员的检查也通过。

第144轮发生在主动重启conversation期间，gRPC返回Unavailable/no children to pick from；保留为计划重启窗口的失败记录。服务稳定后重新启动完整回归。

验证：Go应用及domain测试通过；conversation/history/msg_store service与domain/cache的race检查通过；客户端207项单元测试通过，3项需要显式启用的真实集成测试默认跳过并单独执行；TypeScript和生产构建通过；git diff --check通过。

边界：真实API、组件、WS及数据断言不等于穷尽全部场景。浏览器扩展通道不可用，后续原生Chrome控制无法取得窗口，未完成所有页面的视觉/布局验收；真实麦克风录音、扬声器输出、视频浏览器解码播放及真实移动设备未完成本轮验收。音视频协议测试使用合成的一秒WAV/MP4。未做生产Kafka集群故障或容量压测。

证据：.tmp/qa-two-hour/status.json、round-*.json/log、coverage.json、realtime-results.json、realtime-media-valid.log、combined-final-regression.log、combined-final-results.json、post-restart-combined.log、post-restart-client-message.log、post-restart-client-group.log、recall-audience-final.log、long-connection.json/log、social-integration.log、user-integration.log、message-isolated.log、burst-regression.log（初步退避不足的失败）、burst-regression-fixed.log、projection-retry-tests.log、projection-retry-integration.log；其他检查见 .tmp/qa-web-current.log、qa-build-current.log、qa-go-current.log、qa-race-current.log。结果文件不保存密码和令牌。

## 路由覆盖

| 方法 | 路径 | 成功调用累计 |
| --- | --- | ---: |
| POST | `/api/conversation/list` | 103109 |
| GET | `/api/conversation/sync` | 64485 |
| POST | `/api/conversation/pin` | 177 |
| POST | `/api/conversation/unpin` | 177 |
| POST | `/api/conversation/mute` | 177 |
| POST | `/api/conversation/unmute` | 177 |
| POST | `/api/conversation/mark_unread` | 177 |
| GET | `/api/conversation/unread_count` | 3840 |
| POST | `/api/conversation/clear` | 889 |
| POST | `/api/friend/send_request` | 8673 |
| POST | `/api/friend/open_conversation` | 1770 |
| GET | `/api/friend/request_list` | 8673 |
| POST | `/api/friend/accept_request` | 8319 |
| POST | `/api/friend/reject_request` | 177 |
| POST | `/api/friend/delete` | 531 |
| GET | `/api/friend/list` | 57941 |
| GET | `/api/friend/detail` | 354 |
| POST | `/api/friend/update_remark` | 354 |
| GET | `/api/friend/relation` | 4779 |
| POST | `/api/friend/block` | 1947 |
| POST | `/api/friend/unblock` | 1947 |
| GET | `/api/friend/blocked_list` | 354 |
| POST | `/api/group/create` | 9980 |
| GET | `/api/group/member_task_status` | 5017 |
| POST | `/api/group/update` | 531 |
| GET | `/api/group/detail` | 21922 |
| GET | `/api/group/list` | 66609 |
| GET | `/api/group/search` | 1770 |
| POST | `/api/group/send_request` | 1184 |
| GET | `/api/group/request_list` | 1947 |
| POST | `/api/group/accept_request` | 354 |
| POST | `/api/group/reject_request` | 177 |
| POST | `/api/group/add_member` | 530 |
| POST | `/api/group/remove_member` | 597 |
| GET | `/api/group/member_list` | 1061 |
| GET | `/api/group/member_detail` | 177 |
| GET | `/api/group/self_detail` | 22099 |
| POST | `/api/group/update_nickname` | 2121 |
| POST | `/api/group/add_admin` | 2227 |
| POST | `/api/group/remove_admin` | 530 |
| POST | `/api/group/transfer_ownership` | 353 |
| POST | `/api/group/mute_member` | 884 |
| POST | `/api/group/unmute_member` | 707 |
| POST | `/api/group/mute_all` | 353 |
| POST | `/api/group/unmute_all` | 353 |
| GET | `/api/group/notice` | 21568 |
| POST | `/api/group/update_notice` | 354 |
| GET | `/api/group/config` | 21568 |
| POST | `/api/group/update_config` | 11395 |
| POST | `/api/group/leave` | 177 |
| POST | `/api/group/dissolve` | 951 |
| GET | `/api/history/list` | 19911 |
| GET | `/api/history/pinned_list` | 1089 |
| GET | `/api/history/reader_list` | 177 |
| POST | `/api/msg/send` | 14165 |
| POST | `/api/msg/mark_read` | 5483 |
| POST | `/api/msg/recall` | 503 |
| POST | `/api/msg/update` | 271 |
| POST | `/api/msg/delete` | 355 |
| POST | `/api/msg/pin` | 421 |
| POST | `/api/msg/unpin` | 177 |
| POST | `/api/msg/forward` | 177 |
| POST | `/api/oss/upload_file` | 171 |
| POST | `/api/oss/upload_image` | 171 |
| POST | `/api/oss/upload_avatar` | 171 |
| GET | `/api/oss/resolve` | 513 |
| POST | `/api/user/sign_out` | 176 |
| POST | `/api/user/update_password` | 176 |
| POST | `/api/user/delete` | 176 |
| POST | `/api/user/update` | 1966 |
| GET | `/api/user/detail` | 60220 |
| GET | `/api/user/search` | 1770 |
| GET | `/api/user/config` | 35795 |
| POST | `/api/user/update_config` | 2655 |
| GET | `/api/user/device_list` | 6740 |
| POST | `/api/user/remove_device` | 176 |
| POST | `/api/user/issue_ws_token` | 171 |
| POST | `/open/user/sign_up` | 1789 |
| POST | `/open/user/sign_in` | 352 |
| POST | `/open/user/send_code` | 1966 |
| POST | `/open/user/reset_password` | 176 |
| POST | `/open/user/refresh_token` | 352 |

## 后续修改审查（2026-12-16）

检查本轮全部差异、会话读重试的调用方、版本校验和缓存发布、按批累加及取消路径，未发现新增会话业务回归。本次修正集中在测试隔离和失败分支：

- QA配置原先仅替换固定的`node: 1`，开发节点或空格变化会失去隔离。改为按顶层字段构造临时配置，并拒绝开发user占用预留1023。节点锁移到系统临时目录以协调不同检出目录，用with确保异常和保留异常栈时也释放。
- 新增成员边界负例原先接受任意异常，会把服务故障误判为权限拒绝；改为核对2703/2404。四角色脚本的拒绝检查也改为明确业务错误码。
- WS回调中的JSON解析异常、意外KICK原先可能成为未处理异常。现在交回测试主流程失败并清理；四角色JSON报告明确记录passed/failed/cleanup_failed及失败原因。HTTPS入口不再降级为WS。
- 长连接测试清理原先依赖被测会话；会话撤销后可能无法注销。现在保存本次临时账号手机号，清理时重新登录。KICK由主流程检测，不在异步回调直接抛错。
- 新增CHATLY_TEST_RESULTS_DIR选项，将审查结果与原120分钟/65分钟证据隔离。

验证：5项Python隔离/跨检出锁回归通过；当前82个API的真实组件联调通过（最终一次27.44秒）；正常四角色WS流程通过；Go conversation/history/domain竞态检查、207项客户端单元测试、TypeScript/生产构建、git diff --check通过。畸形WS帧注入，以及撤销测试会话后通过真实替换连接触发KICK，均按预期失败，JSON状态为failed且cleanupErrors为空；KICK/撤销组合于55秒退出。HTTPS→WSS选择通过传输适配器断言验证，没有做真实TLS握手。本次没有重跑完整65分钟正向长测，原3923秒通过记录保留。

审查证据位于`.tmp/qa-review-20261216/`（full-api-final.log、normal、malformed、kick-revoked、https-mapping等），其他检查见`.tmp/qa-review-go.log`、`.tmp/qa-review-unit.log`及`.tmp/qa-review-build.log`。
