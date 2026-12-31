# 资金运行与验收

本轮范围为CNY（人民币分）、货币钱包、测试模拟充值提现、双人私聊/群聊定向转账、私聊单份及群普通/拼手气/专属红包。6位ASCII数字支付密码使用bcrypt，错误5次锁定15分钟；提现/转账/红包出资每笔验密，领取及系统退回不验密。频道、自转账、支付密码重置、真实支付/银行卡提现未开放。群普通/拼手气最多200份；专属红包一份且指定一名其他成员，新增领取核验当前有效成员及原出资版本。

HTTP入口已在interfaces接入；Chatly设置提供独立钱包和本人记录，私聊/群聊工具栏提供发红包/转账，资金卡片及资金记录均可打开详情。金额在客户端与服务端分别使用BigInt/整数分，支付密码不落客户端存储。结果未知时保留原请求UUID及非敏感参数，查询原请求或按原参数重试；UNKNOWN不是失败，不允许据此另建请求。

## 服务和部署

wallet端口6890、red端口6891；配置见configs/wallet.yaml、configs/red.yaml。仅在模拟环境打开simulated；关闭后拒绝新充值/提现/转账/发红包，原结果查询、领取、退回及outbox恢复继续运行。recharge.allow_without_pay_password控制未设置支付密码是否可充值，不影响提示设置及提现要求。

scheduler只部署一个实例，更新时先停旧进程并等待退出再启新进程；默认服务脚本会管理wallet、red和scheduler。Cron、批次、共享并发和预算位于apps/scheduler/internal/jobs/jobs_refund.go：每5分钟、批次100、两个任务合计最多4个RPC、单RPC5秒、单Job2分钟。YAML只保存数据库、发现及RPC连接参数，不增加调度参数。业务服务使用按ID的Redis锁，MySQL状态锁和唯一键保证资金结算一次。

Redis各主节点需显式启用notify-keyspace-events的E和x（例如Ex），订阅重连与Cluster节点拓扑变化由缓存组件处理。应用不会擅自CONFIG SET共享Redis。通知可以丢失，scheduler扫描主库补偿到期及待退回；Redis故障会保留待办并延迟退回，不延长领取期限。满队列、续租丢失、outbox坏载荷和重试故障写日志。Cluster拓扑变化的生产故障演练尚未执行。

资金事件使用独立MQFundingEvent和CHAT_MSG_FUNDING，msg_store原消费组同时订阅CHAT_MSG、CHAT_MSG_BATCH_FORWARD、CHAT_MSG_FUNDING。只创建一个消费组客户端；按topic分派解码。毒消息、原事件身份冲突及代次错误沿用整个消费组退出规则，不承诺topic之间故障隔离或跨topic顺序。消息SEQ由共同会话锁生成。先部署接收协议，再启用资金生产者。

空的隔离开发库初始化现已包含schema_wallet.sql、schema_scheduler.sql；应用不自动迁移。已有库需核对实际结构并显式执行新增表/增量DDL，保留原数据，不能执行reset_all.sql升级。本机swallow-dev的chat库已显式执行两份建表SQL及有效用户开户SQL；原用户和业务数据保留。现有有效用户已通过backfill_wallet_users.sql按当前结构补齐，普通GET不开户。

## 当前协议、数据与只读核账

本轮只维护当前数据结构和协议，不实现旧数据/旧协议兼容、自动开户修复或代码回填工具。历史数据由显式SQL补齐；本机现有有效用户已完成，其他环境仍需按当前schema准备好wallet及wallet_security。缺失记录明确返回未初始化，不能在普通GET、领取或登录时顺带创建/重置凭证。

正常资金核账工具保持只读，用于当前业务的一致性与待办诊断，不承担迁移或修正职责：

```sh
env -u GOROOT go run ./scripts/wallet/cmd/reconcile -cfg configs/wallet.yaml
```

核账使用同一主库REPEATABLE READ快照和DECIMAL汇总，不自动冲正，不将多次读取的汇总拼接为某一时刻的全局总额。工具和应用都不自动执行DDL或SQL补齐；本机库此次变更由明确授权后的维护会话显式执行。

## 验证入口和范围

```sh
# 随机数据库及专用临时Redis：真实服务方法、事务、并发及Lua/业务锁；自动清理。
python3 scripts/wallet/integration_test.py
# 随机Compose项目和临时库，真实进程HTTP/gRPC/outbox/Kafka/msg_store/history；自动清理。
python3 scripts/wallet/api_test.py
# 固定上界、并发上限、失败隔离与取消等本地测试。
env -u GOROOT go test -race ./apps/scheduler/... ./apps/msg_store/... ./apps/internal/funding/... ./apps/wallet/... ./apps/red/... ./apps/interfaces/... ./pkg/fundingwire
python3 -m unittest discover -s scripts/mysql/tests -p 'test_wallet_schema.py' -v
npm --prefix chatly test -- --maxWorkers=4
npm --prefix chatly run build
git diff --check
```

本轮实际通过的隔离资金集成测试覆盖：注册零余额/空支付密码与开户失败整体回滚；充值开关两种值；5次错误锁定；相同原键重试及异参拒绝；并发扣款余额下界；转账领取与主动退还竞争；到期拒绝领取、禁用钱包的退回保留与恢复；红包缓存丢失后的并发领取、损坏候选从固定份额恢复、幂等及一致性详情；过期监听与同ID业务锁；资金outbox发送未知后重试、稳定事件ID与旧token保护；msg_store同事件并发只写一条、异载荷及错误代次拒绝；单快照核账。

真实HTTP/Kafka测试通过：注册开户、支付密码、充值提现、身份防覆盖、私聊转账发领退、红包领取及监听退回、钱包outbox确认、原消费组资金落库、消息outbox确认、历史可读及普通入口禁止伪造/撤回资金消息。此脚本不启动relay/gateway，不代表真实WebSocket送达验收。另有relay单元测试覆盖六类资金事实经msgwire通知编码后，仍保持原消息类型/来源并只投递给私聊双方。scheduler续扫与限并发由单元测试验证；没有等待生产环境5分钟周期或执行积压容量压测。

前端完整测试通过（446项通过、4项跳过，限制4个worker）。首次默认并发运行时，既有两万条列表缓存用例超过5秒，限制worker后全套通过；没有修改该用例或放宽超时。新增测试覆盖分的整数精度、金额上限及原请求按用户隔离。浏览器视觉、交互端到端和真实多节点Redis故障演练未执行；不将其描述为通过。

MySQL表结构及事务约束测试26项通过。SQL示例测试不代表真实渠道、群红包或生产容量验收。

## 2026-12-26本机数据库执行记录

目标为swallow-dev-mysql-1的chat。执行schema_wallet.sql（14表）、schema_scheduler.sql（1表），新增backfill_wallet_users.sql（仅有效用户，预留维护node=1022，按雪花位布局生成ID）。创建wallet 100007条、wallet_security 100007条；缺失钱包0、缺失安全记录0、初始化异常0，所有新余额/冻结/版本为0、密码为空；未创建资金流水/outbox。117条已注销用户未开户。重跑新增0/0。执行前备份：`/Users/saeipi/.codex/backups/swallow/wallet-init-20261226T093918Z`。SQL补齐的2项隔离MySQL测试通过。

[实施方案审查](implementation_audit.md)列出尚未闭合的恢复、核账及验收项目；本机DDL与数据完成不表示整份实施方案已全部验收。

## 本轮缺陷修复验证

2026-12-26复查后，独立Redis回归覆盖错误key类型/畸形份额与预留、写前校验、uint64金额字符串精度及旧代次/令牌隔离。隔离MySQL/Redis集成测试通过红包损坏缓存自动重建且只入账一次、转账/红包退回的在途尝试隔离与过期重试、迟到结算/失败回写不能影响新尝试、核账统计到期未受理义务及正确积压时间。相关模块go test -race和真实HTTP/gRPC/Kafka测试通过。未执行的集群/浏览器/WebSocket验收边界不变；本轮未访问或修改开发库资金数据。

本次全部未提交修改复查新增修复：Redis订阅确认无超时；WalletPanel刷新后残留旧游标及迟到列表响应；跨登录会话残留忙碌状态与旧异步回写。新回归先复现失败，再验证修复。全量Go测试、go vet、相关Redis竞态回归、前端446项通过/4项跳过及构建、SQL结构26项和存量开户2项均通过。真实依赖集成结果仍按实际执行记录区分，不把默认跳过视为通过。

正常业务流程复查修复WalletPanel余额通知误清表单：成功充值提示持续显示，钱包通知刷新读模型时保留用户正在填写的密码。两项新增组件回归先复现失败，修正后通过；全量前端446项通过、4项跳过，构建通过。所有bug检查遵循根AGENTS.md的通用正常流程约定。

群资金验证：隔离MySQL/Redis集成覆盖普通多份红包发送人领取、其他成员领取、余额守恒、剩余到期退回及专属目标限制/幂等；真实HTTP/gRPC/Kafka覆盖群定向转账、随机红包分配及专属发领、共享卡片与定向规则持久化。浏览器实际验证份数、金额、祝福语均可聚焦输入，无资金提交。完整WebSocket投递、集群及容量验收边界不变。

群红包参与者展示通过内部有界批量RPC补充，隔离HTTP测试覆盖修改群昵称后详情优先显示群昵称；group/red单元测试覆盖显式目标去重、上限、昵称/头像、仅可见参与者范围。Chatly回归覆盖微信式明细行及查看手气不领取、钱包同级导航与密码设置返回原草稿。浏览器自动化连接不稳定，完整实际页面流程仍需手动验收。
