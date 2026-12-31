# 会话服务

原生gRPC提供会话列表、同步、未读总数、个人设置及Access/ValidateMembers。HTTP JWT由interfaces处理；可信UID显式传入，内部调用使用xrpc凭证。SQL和Redis操作封装在domain，service编排业务和显式写事务。

## 两万好友、两万会话的同步协议

好友/群继续使用各自版本游标；不因添加好友强制创建会话。客户端独立、并行加载联系人与会话。

1. 首次进入用 POST list(recent_first=true, limit=50) 按最新可见消息时间与会话 ID 降序展示最近活动会话。客户端持久化 `latest_cursor`，后续普通 list 从该位置正向发现新活动；置顶和去重由客户端完成。公共消息只写会话级投影，不增加成员写扩散。
2. `GET /api/conversation/sync`以sync_token为上一轮基线，cursor为本轮发现位置，limit默认50、最大500。返回本页changed_ids、removed_ids、full、has_more、next_cursor及本轮候选sync_token。全量按本人关系的conv_id递增分页，增量按索引元组分页，不一次返回全部ID。
3. 客户端仅对本页changed_ids调用`POST /api/conversation/details`，JSON为conv_ids；details实时校验归属并返回详情及不可见ID，不再确认新协议的同步进度。
4. 本页记录、删除和下一页sync游标在一个IndexedDB事务提交后才推进；首批50、后续500，边加载边展示。中断后继续已持久化的位置；完整轮次成功后才保存候选sync_token为基线。
5. 全量期间保留旧记录，以本地代次标记已同步记录，末页成功才清理旧代次；空增量不清空列表。同步凭证只承载水位和位置，不承载未读映射。客户端根据本地记录维护未读总数，服务端UnreadCount仍是独立、较重的逐批查询，不在同步热路径调用；它沿用普通列表计数，公共撤回后可能少算。

同步凭证按UID和用途隔离，Redis命名空间sync:v3，baseline与page分别存储，保留7天；每个成功分页通过一次pipeline按同一到期时间发布基线和后续游标，末页也恢复/续期该轮固定水位的基线。有效page可重建丢失的候选基线，token保持不变；空增量通过GETEX读取并续期原基线。发布失败返回执行错误，不让客户端推进位置。无全量ID快照和两分钟完成期限。新协议由客户端负责原子提交数据与基线，服务端不维护逐页完成状态；提前使用候选token只会损害该客户端自己的同步完整性，不能授予访问权限。

## 变化索引与有界查询

chat/message各自维护conversation_sync_pending/change/clock；conversation只运行chat索引器，message索引器由msg_store运行，统一复用pkg/convsync。源业务与pending在同库事务提交；uid=0为共享变化，正数为本人变化。每100ms检查最老 pending，索引器事务锁时钟、按首次登记时间领取最多500个可锁定项、更新最新变化位置、删除pending并提交批次水位。失败回滚重试；共享消息只写一条共享变化，不遍历成员。

每轮捕获两个已提交上界及代次，后续页沿用固定上界。chat内通过domain/query独立读模型，以EXISTS本人有效user_conversation过滤共享候选后分页，保留本人删除墓碑；不把跨表查询混入单表Repository。message跨库不JOIN，每次有界读取候选后批量校验归属，保存最后扫描元组。每次请求跨两库最多8批、每批最多500项。消息域候选稀疏时逐批扩大扫描量，填满输出后按最后实际扫描的候选保存位置；空页仍可能有下一页。

同页按ID去重，跨页及两个源之间允许重复，客户端按ID幂等覆盖。索引只保存最近位置，翻页期间某行被推进到上界之后时，本轮可能不返回它；候选基线仍停在旧上界，下一轮会发现新版本。索引代次改变时分页返回3409；基线失效时重新全量。它是最终一致同步，既不冻结详情也不承诺跨库/跨页快照。

## 列表详情与权限

按ID详情先以errgroup读取本页共享sync_ver、本人有效关系的 state_ver、min_visible_seq、clear_seq、created_ts及history的versions_only消息epoch/提交水位/已读/个人操作版本；详情指纹包含消息事件水位、共享总数、个人状态版本及存储基线；热命中不读取完整资料/设置、不折算未读或读取摘要。缺失项才补完整源，发布前再次校验完整紧凑版本。ProjectionCache只保存按消息事件、历史边界及摘要版本验证的预览指针，不保存未读。普通未读每次由当前共享计数和成员基线计算。摘要候选跨会话批量读取，每批最多500个位置，个人删除和名单同样批量读取；仅缺失或不可见的候选继续回扫，最多8个并发、每页500条，SQL限制在排他历史下界之后。恢复复用已加载的完整消息源，结束后批量重读核对。单批任何源变化不发布本批恢复值，详情含首次读取最多尝试6次，版本冲突时按20ms指数退避，累计等待最多620ms，不逐条读取历史正文。

ConversationListCache按UID/conv_id保存详情，TTL2分钟控制空间；实时SQL紧凑源指纹匹配才使用，按UID隔离的Hash通过HMGET批量读取、HSETEX原子写入各字段2分钟TTL，protobuf信封保存版本及详情。热命中跳过投影和正文加载（没有缺失正文时不发MessageBodies RPC）；缺失项正文批量查询。singleflight只合并同用户同有序ID批次的在途请求，完成即忘记，各RPC独立反序列化。旧回源覆盖只导致版本未命中，无需增加成员写扩散或跨服务双删。Redis故障返回执行错误。

列表/同步均不启数据库事务，多表普通查询允许短暂延迟。成员移除、清空/入群边界始终通过当前SQL检查，缓存和游标不授权。计数规则排除自己发送、撤回、个人删除及不可见/非计数消息；普通列表采用共享总数减存储基线，公共撤回后可能少算，不以SEQ相减计数。分页期间的后续变化通过推送或下一轮增量收敛。客户端在后台导入前建立WebSocket，已知ID的刷新等待当前同步结束后执行；已确认的已读水位避免旧详情响应恢复未读。

## 列表与同步边界

POST list 以 `(最新可见消息时间,会话 ID)` 为游标。`recent_first=true` 从最新活动向前分页，`next_cursor` 指向本页最早位置，`latest_cursor` 指向查询时的最高活动位置；默认模式从游标正向分页，返回的 `next_cursor` 在持久化本页后继续查询。排序不按置顶分组。POST details 按 ID 获取详情。`/sync` 用于发现关系、设置等非消息变化和全量导入，也可能返回消息域变化。客户端以会话 ID 幂等合并两路详情；持续在线时定期运行 `/sync`，补齐时间游标遗漏的变化。

普通列表先用公共/个人活动时间索引筛选候选，再校验本人关系及当前可见性；同一用户、方向、游标和页大小的排序结果短时缓存 3 秒，详情与权限仍实时读取。缓存未命中时仍会读取候选并在服务内排序，首次查询或候选很多时仍可能较重，不能视为按页大小有界的查询。UnreadCount 仍需遍历本人关系，恢复预览和换算历史边界可能扫描消息区间。异步活动投影晚于游标时，该次变化可能漏掉；下一轮 `/sync` 可补齐。置顶由客户端排序；关系和可见性变化由 `/sync` 与已知 ID 刷新补齐。message 共享同步候选仍受全系统活跃量影响。

conversation只有会话库连接池，不配置message_mysql；消息源、元数据、正文、水位及变化候选通过history内部RPC读取，按ID/位置批量传递，不逐条RPC读取正文。Vite代理启用keep-alive。当前表和索引见 scripts/mysql/README.md；手工修复业务数据仍需登记pending。

## 验证

```sh
sh scripts/proto/conversation.sh
python3 chatly/scripts/generate_api.py
env -u GOROOT go test ./apps/conversation/... ./apps/interfaces/... ./domain/... ./api-test/...
```

设置SWALLOW_LIST_TEST_DSN后运行`go test -race ./apps/conversation/internal/service ./domain/cache`，使用随机临时MySQL库和独立Redis。覆盖两万好友/会话、41页、超过5000无关变化、跨用户游标隔离、分页中索引行更新、代次切换、冷投影、已读/删除/成员边界。HTTP验收与容量边界见[报告](../../api-test/conversation-list/load-test-report.md)。

## 消息域边界与部署

conversation、group不连接消息数据库。配置grpc.history.service_name指向history注册名，grpc.*.timeout约束内部调用，service_secret和namespace须匹配；删除旧message_mysql配置。接口、服务和客户端使用同一份当前协议重新构建。

history的内部查询不回调群/会话服务；当前UID、会话类型和位置由可信服务显式传入，实时归属及历史边界由conversation/group在各自业务入口判断。清空和入群读取失败直接失败并回滚，不使用零水位或跨库连接降级。

测试中的消息库由独立fixture拥有，服务查询经bufconn连接真实MessageQueryService；测试数据准备及索引推进不再借用生产QueryDependencies的数据访问对象。未设置SWALLOW_LIST_TEST_DSN时专用MySQL用例仍明确跳过。

## 列表索引升级

### 消息活动排序投影

chat 中的 `conversation_public_activity` 和 `conversation_personal_activity` 只保存排序所需的公共/个人摘要、个人删除标记及投影版本，不复制未读或已读字段。conversation 以独立消费组订阅 `CHAT_MSG_STORE`，只按会话和明确目标读取 history 的权威 `MessageSources`，以数据代次和事件水位幂等写入 chat；公共事件不遍历群成员。新消费组从当前 Kafka 位置开始。时间游标查询只读取已有投影候选；旧会话仍由 `/sync` 全量导入，后续消息会使其进入时间游标查询。按 ID 详情、未读及个人删除等异常预览恢复仍读取 history。排序可能短暂落后于已提交消息，权限与个人可见边界始终取当前 chat 数据。

已有 chat 库须依次执行 [活动投影迁移](../../scripts/mysql/migrations/202612210001_conversation_activity.sql) 和 [时间索引迁移](../../scripts/mysql/migrations/202612210002_conversation_activity_time.sql)，再部署含 `consumer` 配置的 conversation。无需重建业务表；客户端使用新的时间游标协议。消费组故障会退出服务并保留未确认偏移，恢复后重读权威状态。投影仅服务普通排序，不作为授权、正文或未读的权威源。

当前 schema_conversation.sql 定义 user_conversation(uid,member_status,removed_ts,conv_id,state_ver) 覆盖索引；ListIDs 显式使用该索引。按 ID 校验详情时另读个人行的历史边界和创建时间，可使用 (uid,conv_id) 主键。初始化脚本只用于空开发库或测试库，不在应用启动时迁移。MessageSources 的 versions_only 用于紧凑版本读取。

会话详情缓存需要HSETEX（与当前消息正文缓存相同，Redis 8+/Valkey 9）。序列化独立等待者结果使用显式protobuf槽位保留nil位置，不缓存已完成的权限判断；所有字段过期后Hash回收。压测默认并发300，成功QPS目标严格大于6000、零失败，50条热页与50/500条轮转分别报告，不宣称两种工作量容量相同。

普通列表未读数为共享总数减个人存储基线，负差截为零。公共撤回已读、本人发送或本人删除的消息后可能少算，直到该用户已读水位实际推进并重算基线；未推进时可能持续少算。缺少成员行时基线为零，定向未读可以使成员基线为负。普通列表复用批量消息水位和已读状态，不查询或聚合撤回账。部分已读、入群及清空边界仍按需精确计算。详情、预览投影和排序缓存分别保留。纯已读变化使详情失效，但复用预览；个人删除与消息事件水位同事务提交，因此仍使预览失效。

已确认的取舍：公共撤回后的上述少算是为避免写扩散和列表聚合而接受的行为，不作为 bug；若该用户始终没有实际推进已读水位，少算可能一直存在。未读多算、边界换算不准或已读推进后仍不准确不在取舍范围内。

入群或清空边界超过已读位置且未覆盖末尾时，按批调用 `MessageCountBases`，统计边界后仍可见且应计数的消息，换算出当前投影的成员基线。独立总未读逐批汇总，排序预览恢复只解析预览。

## 预览批量读取验证

`TestColdListBatchesPreviewQueriesAndReusesPreviewAfterRead` 在隔离MySQL中验证500个普通冷会话只使用一次摘要候选RPC、一次包含删除和名单的候选SQL；纯已读更新复用预览，真实个人删除事务使其失效且不影响其他会话相同SEQ。`TestPreviewMetadataBoundsTotalCandidatesAndDeduplicatesViews` 验证1000个候选拆成两个最多500位置的批次。白名单、撤回引用、清空/入群边界、成员移除及并发源变化继续由列表集成回归覆盖。

`TestUnreadTotalRevalidatesCountsWhenPreviewIsCached` 验证热预览下边界计数期间发生个人删除时重读当前批，不累加跨版本计数。上述为工作量与正确性断言，不代表新的HTTP吞吐或延迟分位数结果。

### 个人关系与分区

列表、排序和未读汇总按 uid 查询 user_conversation 的有效关系，使用其中的角色、个人清空及入群边界。共享资料和全局清空仍按 conv_id 批量读取 conversation。成员管理、清空写入和独立访问鉴权仍使用 conversation_member。两种分区键须在同一 chat 库内支持本地事务。

入退群、移除、重新加入、角色及历史边界变更必须在同一事务同步个人行、推进 state_ver 并登记同步变化。只修改成员表不会撤销已投影的列表访问权。存量库切换前运行 [只读核对](../../scripts/mysql/examples/check_list_membership.sql)，双向核对有效成员和个人行，检查缺行、状态冲突、角色和边界偏差。单向删除好友只设置私聊 removed_ts 时仍视为正常。有差异时先核对来源并修正投影、版本及同步待办；不要通过清零 removed_ts 修复边界。

设置 SWALLOW_LIST_TEST_DSN 后运行 go test -v ./apps/conversation/internal/service -run TestListPartitionedPage。隔离库分别按 uid 和 conv_id 分区，通过 EXPLAIN 验证个人查询只访问一个分区。50 个有效会话、普通摘要、无回扫和重试时，按 ID 详情冷读 12 条 SQL，热读 3 条。

黑名单列表可见性复用 user_conversation.removed_ts：拉黑、解除在friend同一事务写入个人投影及同步待办。普通列表、详情、全量/增量同步和未读汇总沿用实时有效个人行过滤，不按对方黑名单隐藏本人的列表；主动查看历史不解除该移除状态。
