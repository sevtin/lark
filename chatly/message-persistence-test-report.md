# 消息持久化、空洞与补全测试（2026-12-18）

本轮基于当前未提交代码，结合确定性回归、真实 HTTP/Kafka/MySQL/WebSocket、故障注入与真实 Chrome 验证。未发现新增的持久化、空洞补全或权限隔离缺陷；本轮未修改业务实现。

## 参照与判定原则

参照 [Telegram 更新恢复机制](https://core.telegram.org/api/updates) 与 [Telegram Desktop SparseIdsList](https://github.com/telegramdesktop/tdesktop/blob/dev/Telegram/SourceFiles/storage/storage_sparse_ids_list.cpp)，核对本项目已约定的行为：

- 保存同步位置，以权威查询恢复遗漏；实时通知不能代替持久化结果。
- 消息记录与已确认范围分别维护。没有消息的数字位置不等于尚未查询的范围，不按连续 SEQ 猜测丢失。
- 只有实际查询覆盖才能消除对应空洞；单点校准不能确认点与点之间的范围。
- 重试保持原 UUID；缓存所有权、请求代次及权限变化阻止旧任务覆盖新状态。

仅借鉴上述原则，不将 Telegram 的 pts 连续性算法套用到本项目允许空洞的消息 SEQ。

## 测试矩阵与结果

| 维度 | 本轮验证 | 结果 |
| --- | --- | --- |
| 客户端确定性回归 | 覆盖大整数、区间运算、事务回滚、消息/游标原子提交、断开片段、单点校准、范围重开、分页预算接续、旧请求/旧所有权拒绝、删除屏障、撤回原位置、重试期限、视口代次、滚动接线 | 302 项通过，4 项显式集成测试默认跳过 |
| 服务端并发与事务 | history、msg、msg_store、conversation、domain、msgpolicy、convsync，使用 `-race -count=1` 实际重新执行 | 全部通过；无测试文件的包不计为用例覆盖 |
| 私聊真实收发 | 临时账号、真实 ChatStore/HTTP/WebSocket、持久命令结果、消息确认及部分已读 | 显式消息流集成通过 |
| 真实持久化恢复 | 350 条新消息；旧窗口个人删除、草稿、Store 重开、删除屏障、失效同步基线重建 | 显式持久化集成通过 |
| 多角色与可见性 | 群主、管理员、普通成员、非成员；公开/限定可见、个人删除后撤回、离线重连、移除成员后拒绝历史和新下行 | 四角色真实 WebSocket 测试通过 |
| 并发幂等与精确未读 | 50 轮，每轮 25 个唯一 UUID 各提交两次，同时并发查询会话及总未读；等待实际落库与 WS 下发 | 1,250 个唯一消息的全部轮次通过 |
| 多账号业务边界 | 10 个独立账号的组件/API 联调；历史可见开关、后入群/移除/重新入群、权限、并发幂等和未读矩阵等 | 24 组场景通过，4,233 次 API 调用记录，清理错误为空 |
| 过滤空页 | 两条公开消息之间插入 450 条其他成员限定可见消息；普通成员查询连续两页为空但仍有下一页 | 游标与覆盖前进，最后公开消息正常出现，不泄露隐藏正文，已扫描范围的 holes 清空 |
| 完整本地翻页 | 对已有专用 QA 私聊固定上界逐页读取，并按撤回投影与服务端历史核对；重开 Store 后注入网络故障再次遍历 | 1,233 条展示记录，在线/离线各 25 页；离线缓存翻页无新增历史网络请求，无重复遗漏 |
| 命令恢复故障 | 丢失 ACK、发送前断网、结果查询暂时失败、重试期限到期、缓存所有权替换 | 已提交消息由结果查询确认；未知命令保持原 UUID/期限；到期不自动重发；旧所有权写入被拒绝 |
| 权限丢失恢复 | 已缓存群转让群主后退群，重新启动 Store，再显式查询该群并尝试发送，随后打开有效私聊 | 启动不被无权群阻断，显式读取仍拒绝，新命令不落盘，有效私聊可正常使用 |
| 进程崩溃与真实数字空洞 | 仅锁定 QA 会话摘要行，确认独立发号已推进后 SIGKILL msg_store，使尚未提交事务回滚；释放锁并重启 | 原水位 5816，5817 没有消息；3 个已受理命令重放到 5818～5820，原 UUID 重试无重复 |
| 真实空位的客户端补全 | 针对上述 5817 查询历史与单点状态，确认实际扫描覆盖；重新取得缓存所有权后继续同步 | 5817 不展示、不保留为未知 hole；新所有权保留已确认覆盖，不无限补查 |
| 真实浏览器 IndexedDB | Chrome 中完整草稿刷新恢复；断网发送显示等待发送；断网翻阅缓存；恢复网络后确认；再次刷新读取 | 全部观察通过；MySQL 按该 UUID 交叉核对恰好一条消息（SEQ 5821） |

## 本轮执行与证据

常规验证：

```sh
cd chatly
npx vitest run --maxWorkers=4
npm run build
```

服务端验证（仓库根目录）：

```sh
env -u GOROOT go test -race -count=1 ./apps/history/internal/service ./apps/msg/internal/service ./apps/msg_store/internal/service ./apps/conversation/internal/service ./domain/... ./pkg/msgpolicy ./pkg/convsync
git diff --check
```

真实链路入口：

```sh
# 在 chatly 目录执行；固定验证码仅用于本机开发配置。
python3 scripts/ui-integration.py
CHATLY_MESSAGE_INTEGRATION=1 CHATLY_TEST_CODE=666666 npx vitest run tests/message-flow.integration.test.ts
CHATLY_PERSISTENCE_INTEGRATION=1 CHATLY_PERSISTENCE_FIXTURE=<专用QA账号文件绝对路径> npx vitest run tests/message-persistence.integration.test.ts
CHATLY_GROUP_INTEGRATION=1 CHATLY_BURST_INTEGRATION=1 CHATLY_TEST_CODE=666666 CHATLY_TEST_RESULTS_DIR=../.tmp/message-qa-20261218/roles node scripts/group-visibility-integration.mjs
```

本机原始证据位于仓库 `.tmp/message-qa-20261218/`，不进入版本控制：

- `full-ui-results.json`、`roles/burst-results.json`：多账号组件联调、四角色与并发结果。
- `persistence/message-persistence.json`：真实删除、草稿与基线重建结果。
- `empty-pages.json`、`client-pagination.json`：过滤空页及在线/离线分页。
- `outgoing-fault-client.json`、`permission-recovery.json`：命令故障及权限恢复。
- `sequence-gap.json`、`real-gap-client.json`、`mysql-audit.json`：进程故障、物理空位、客户端覆盖及数据库交叉核对。
- `browser-checks.json`：真实 Chrome 操作观察记录，不是自动化布局断言。
- `scratch-tests/`：本轮复用并适配的临时故障测试；执行后已移出客户端测试发现目录，避免普通 `npm test` 意外触发真实服务写入。

账号凭证只保留在忽略目录的受限文件，不写入报告。测试使用随机临时对象及明确的专用 QA 账号；未重建业务库、未清空共享 Redis。临时群和账号由相应脚本清理；专用 QA 私聊的测试消息保留供核对。故障测试只终止并恢复 msg_store，结束时 11 个服务均运行；浏览器网络已恢复为 No throttling。

## 测试预期修正与边界

复用分页脚本时，首次断言将含撤回消息的私聊展示序列与原始物理事件序列直接比较，出现失败。定位后按已有 `displayMessages` 规则投影服务端结果，仍对全部位置及顺序进行严格比较，复验通过。另一次故障脚本初次选错专用私聊，服务端正确返回 2703；改为通过好友接口取得实际会话后再执行故障测试。两者均为测试适配错误，未据此改动业务实现。

本轮真实后端配合 Node/Vitest 的消息仓储使用 fake-indexeddb；真实浏览器补测使用 Chrome IndexedDB，但未模拟浏览器进程被强制终止、整机掉电、存储配额耗尽或磁盘损坏。本轮不包含 Kafka/MySQL 多节点网络分区、跨机房容灾，也未重新执行 65 分钟凭证轮换或更长时间的持续负载测试。分页和故障结果不能替代这些容量及容灾验证。
