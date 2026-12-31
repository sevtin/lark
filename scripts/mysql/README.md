# IM 数据库脚本

会话普通排序新增 chat 辅助表 `conversation_public_activity` 和 `conversation_personal_activity`。空库由 `schema_conversation.sql` 创建；已有库执行 [202612210001_conversation_activity.sql](migrations/202612210001_conversation_activity.sql)，随后部署 conversation 的独立 `CHAT_MSG_STORE` 消费组。旧会话的缺失投影在首次普通排序时按批从 history 回填，不重跑初始化脚本。投影是异步数据，message 表仍为权威源。

本目录维护当前使用的最终 SQL 及本次摘要合并所需的迁移脚本。历史版本通过 Git 历史查询；不要将旧迁移链与当前初始化脚本混用。

## 数据库与文件

| 文件 | 用途 |
| --- | --- |
| schema_scheduler.sql | scheduler 配置的 mysql.db：任务执行记录；当前配置使用 chat，保留 DATETIME 开始/结束时间，其他时间为毫秒；空库初始化包含，已有库显式部署 |
| schema_user.sql | chat：账户、资料、配置、登录会话 |
| backfill_wallet_users.sql | 显式SQL补齐有效用户的CNY零余额钱包及空支付密码记录；不覆盖已有记录，不接入应用启动 |
| schema_wallet.sql | chat：钱包、红包及预分配份额、测试充值提现、内部转账、资金流水及统一 outbox；已接入空库初始化和首期业务服务；Redis List预领取、恢复及事务边界见 [钱包设计](wallet_design.md) |
| schema_conversation.sql | chat：共享会话、成员、个人会话及同步索引 |
| schema_friend.sql | chat：好友、黑名单、好友申请 |
| schema_group.sql | chat：群配置、公告、申请、异步成员批次 |
| schema_user_list.sql | chat：好友和群列表同步状态 |
| schema_message.sql | message：正文、计数和水位、幂等记录、摘要、名单、outbox、发号与同步索引 |
| merge_message_previews.sql | message：将旧摘要迁移至提交头和个人状态，可在停写期间重试 |
| schema_message_relation.sql | message：置顶和个人删除 |
| schema_conversation_sync.sql | 两库同步三表的统一定义，嵌入两份初始化脚本 |
| reset_all.sql | 清空并重建开发/测试库，不导入种子数据 |
| seed_dev.sql | 仅用于空开发库的用户与好友关系种子 |

钱包与红包的开发步骤见[钱包、红包与转账实施方案](wallet_red_implementation.md)，包含注册开户、支付密码、同库记账、可信消息入口及每5分钟扫描补偿。首期代码已接入，实际验证及未执行的检查见[scripts/wallet](../wallet/readme.md)；不表示共享开发库已部署新表。

`examples/` 保留当前协议的列表同步、消息可见性/未读查询及摘要重建示例。示例中的身份、权限、边界和参数由业务服务提供，不能直接作为公开接口或用于升级数据。

业务数据正确性由程序和事务保证，不新增 `CONSTRAINT ... CHECK`。保留主键、唯一索引、NOT NULL 和已有发号表外键。应用启动不自动迁移，不使用跨库 JOIN、外键或事务。

已有 chat 库增加群聊 @所有人权限配置时执行 `migrations/202612240001_group_mention_all_policy.sql`；默认仅群主和管理员，群主可改为全部有效成员。新库由 `schema_group.sql` 创建该列。

## 初始化和已有数据

基础脚本包含 DROP TABLE，`reset_all.sql` 会删除 chat、message 及旧版三个业务库的全部数据。它们只用于明确授权的空开发库或专用测试库，不能用来升级需要保留数据的已有库。

本机开发入口见 [开发环境](../dev/readme.md)。明确需要清空开发数据时执行：

```sh
python3 scripts/dev/reset.py
python3 scripts/dev/services.py start
```

reset.py 校验 swallow-dev 容器与 chatly02 Kafka、停止本机应用、重建库表、生成共同 epoch、导入种子并将本项目四个 Kafka 消费组偏移移到最新位置，避免旧代次消息进入新库。它不会清空共享 Redis 或 Kafka Topic。普通 reset_all.sql 只重建表，不初始化 epoch 或种子；完成必要的代次、缓存和发号协调前不能对外服务。

已有库的后续结构变更应基于实际结构编写并验证增量 SQL，先停相关写入器并备份，执行后核验数据和水位，再启动配套应用。不要直接重跑本目录初始化脚本。本轮开发库结构变更已经执行，执行前 SQL 和双库数据备份保存在仓库外，不将一次性升级脚本作为最终 DDL 留在本目录。

## 消息存储与保留语义

- `message_event`、`message_mention` 已移除。消息与事件仍独立发号，提交水位和 `change_seq` 用于版本校验及去重，不以发号预留水位代替已提交位置。
- @名单仅保存在消息正文。msg 校验目标，历史及实时通知返回正文中的 mentions；当前没有依赖独立索引的按用户检索 @ 接口。
- `message_request_receipt` 保存幂等判定、保留期及无正文命令终态（结果码/说明、关联SEQ/ID）。history/result按回执结果码返回committed/rejected，尚无回执时返回unknown。通知仍由outbox投递，重复请求不重放旧正文。`expires_ts=0` 表示本数据代次永久保留；未实现自动清理任务，不能擅自缩短幂等窗口。
- `message_user_delete` 主键为 `(conv_id,uid,msg_seq)`，不保存独立 delete_id。`idx_deleted_message` 支持撤回时查询已个人删除的成员。
- `message_pin` 使用 `(conv_id,deleted_ts,pin_id)` 索引支持按置顶 ID 分页。个人会话保留文件夹和置顶设置，但不维护未使用的文件夹索引。
- message 的 `forward_parent_id`、`sender_platform`、`sender_avatar`、`updated_ts` 继续保留。会话类型快照不代替实时授权；UID、会话 ID 和 SEQ 的外部编码遵循协议。
- 普通列表未读数为共享总数减个人存储基线，负差截为零。公共撤回后可能少算，直到该用户实际推进已读并重算基线；未推进时可能持续少算。部分已读、入群及清空边界仍按需精确统计。成员基线允许为负。公共消息不按接收者写扩散。
- chat 的活动排序投影使用 `conversation_public_activity(preview_srv_ts,conv_id)` 与 `conversation_personal_activity(uid,preview_srv_ts,conv_id)` 时间索引。已有库先执行 `202612210001_conversation_activity.sql`，再执行 `202612210002_conversation_activity_time.sql`；初始化脚本只用于新库。
- 入群和清空边界位于 chat，消息正文、名单、个人删除及已读位于 message。正文仅保存一份，公共消息不进行逐接收者写扩散。

[可见历史与未读查询](examples/message_read_diffusion.sql) 假定调用方已经核验身份和历史边界；没有提交水位行时按零未读处理。[摘要重建](examples/rebuild_message_summary_heads.sql) 只重建摘要，不修复计数或推进同步版本；维护前备份并停读写，完成后处理相关缓存和同步变化。

## 会话与列表

[列表关系核对](examples/check_list_membership.sql) 在 chat 库双向检查有效成员与个人投影。允许单向删除好友的私聊保留移除时间，仍核对其成员状态和历史边界。脚本只读，不自动恢复关系。

conversation_member 保存权限、成员版本和历史边界；user_conversation 保存按用户查询的关系投影及个人设置，两表用途不同。共享资料版本、个人状态版本、消息事件版本及好友/群列表版本各自维护，不相互替代。

friend.remark 是私聊备注的权威值，user_conversation.remark 是查询投影；创建私聊、好友备注更新和物理清理均由业务事务同步。软删除好友保留备注，群和频道的个人备注独立维护。

chat/message 各自维护 conversation_sync_clock、pending、change。源写入与 pending 同库提交，索引器推进已提交批次；重建同步索引必须更换 state_id。手工修复业务数据也需要登记同步变化，不能仅改源表。

同步三表以 schema_conversation_sync.sql 为唯一维护来源：

```sh
python3 scripts/mysql/generate_sync_schema.py
python3 scripts/mysql/generate_sync_schema.py --check
```

## 开发种子

seed_dev.sql 创建 100001 个用户、首用户的 100000 个双向好友及配套私聊、成员和个人会话，无消息、群、黑名单或登录会话。账户为 dev00001–dev100001，手机号为 +86 13000000001–13000100001，密码为 12345678；按当前用户服务规则保存一次32位小写 MD5。UID 为 100000–200000，会话 ID 为 100000–199999，后续自增值分别为 200001、200000。其余种子主键使用预留 node=1023 的雪花 ID，在线实例不能占用该 node。

新库的 user_account.uid 和 conversation.conv_id 由 MySQL 自增，从 100000 开始；注册和创建会话使用插入后返回的 ID。已有库切换结构时应按上文流程停写、备份并执行增量 ALTER。若旧记录已有较大的雪花 ID，自增值会从现有最大值之后继续，不能将已有库的下一 ID 强制设回 100000。

已读和发号记录首次操作时惰性创建。种子只能在空库执行，不能用于修复已有数据。

## 验证

```sh
python3 -m unittest discover -s scripts/mysql/tests -v
python3 scripts/mysql/generate_sync_schema.py --check
git diff --check
```

测试仅使用随机命名、网络隔离的 MySQL 8 容器，不读取本机业务配置。覆盖当前初始化、索引与唯一键、关系和列表同步、种子、消息可见性、未读及存储精简约定。应用层验证使用 `scripts/msg/api_test.py` 及各应用测试。

跨群申请通知查询新增成员索引 `idx_member_approval(member_uid,member_status,role,conv_id)`。空测试库使用更新后的最终DDL。已有库需先核对索引，再按既有升级流程添加该索引；本次开发未对已有库执行结构变更。不要通过重建表升级。

## 消息同步结构升级

新增message_change，主键为(conv_id,owner_uid,event_seq,msg_seq)，共享变化owner_uid=0，个人变化仅本人。它与源写入同事务提交，先保留整个数据代次的变化位置；未实现自动清理，不可仅删除旧行而继续接受跨过缺失记录的有效基线。

conversation_member.join_ver记录最近加入时的成员版本，不随群共享资料或发送权限变化。已有库应先停相关写入器、备份并核验结构，再执行以下增量（仅各执行一次；不要重跑初始化脚本）：

```sql
ALTER TABLE chat.conversation_member ADD COLUMN join_ver bigint unsigned NOT NULL DEFAULT 0 COMMENT '最近加入时的成员版本';
UPDATE chat.conversation_member SET join_ver=member_ver;
ALTER TABLE message.message_request_receipt
 ADD COLUMN result_code int NOT NULL DEFAULT 0 COMMENT '终态结果码',
 ADD COLUMN result_msg varchar(512) NOT NULL DEFAULT '' COMMENT '拒绝说明',
 ADD COLUMN msg_seq bigint unsigned NOT NULL DEFAULT 0 COMMENT '生效位置',
 ADD COLUMN srv_msg_id bigint unsigned NOT NULL DEFAULT 0 COMMENT '关联消息ID';
CREATE TABLE message.message_change (
 conv_id bigint unsigned NOT NULL,
 owner_uid bigint unsigned NOT NULL,
 event_seq bigint unsigned NOT NULL,
 msg_seq bigint unsigned NOT NULL,
 created tinyint unsigned NOT NULL DEFAULT 0 COMMENT '是否新建位置',
 PRIMARY KEY(conv_id,owner_uid,event_seq,msg_seq)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;
```

仅维护当前开发协议，不读取或恢复旧版本命令结果。上线配套history/msg/msg_store/friend/group/conversation/interfaces及当前Chatly协议前完成结构核验。此文档给出升级步骤，不表示已对本机业务库执行。

message_change.created标识新建物理位置。新建且本人不可见的消息不触发旧缓存范围失效；编辑、撤回原位置及个人删除仍需校准。它只描述变化类型，不保存正文或展开成员。

### 公共撤回后的列表计数

当前初始化脚本不创建 `message_recall`，个人状态不写入 `folded_event_seq`。已有库中的旧表和旧列不影响当前服务，本次切换不执行破坏性删除。列表读取不再使用撤回账；公共撤回只减少共享总数，可能使部分成员少算未读。用户实际推进已读时从当前消息状态重新计算基线。示例见 [可见历史与未读查询](examples/message_read_diffusion.sql)。

该少算是已确认的设计取舍，不作为 bug；没有实际已读推进时不保证自动恢复。部分已读与入群、清空边界仍应精确，任何多算或已读推进后仍少算都应按计数错误排查。

## 消息摘要合并

新库直接使用当前初始化脚本。旧库升级前停读写，备份 `message_commit_head`、`message_read_state` 和 `message_summary_head`。在独立的 MySQL 8.0 客户端会话中运行 [迁移脚本](merge_message_previews.sql)，不要使用强制忽略错误选项。迁移和重建使用 `DELIMITER` 和一次性存储过程，需要创建、执行和删除过程的权限。不要并发运行维护脚本。成功后自动删除过程，失败时下次执行会先清理同名过程。

1. 脚本在加列前检查旧摘要的提交头和 `0 < visible_from_seq <= msg_seq <= 已提交消息水位`。出现错误时先修复源数据。
2. 每张 InnoDB 表一次添加三列。DDL 隐式提交，回填失败不会撤销加列。保持停写并重新运行原脚本即可跳过已完成的加列步骤。如果单表仅有一两列或定义不符，脚本拒绝继续，需对照建表脚本核查。
3. 两表摘要字段全部为零时才在同一事务内回填，缺少个人行时建立零基线行。已有非零摘要时仅核对。双向核对公共及个人摘要，目标表多出的非零摘要也会报错。三个摘要字段全为零的状态行可保留。写入失败或提交前核对不一致均回滚数据变更。
4. 确认 `missing_heads` 和 `mismatched_previews` 均为零后再切换服务。旧表移走且两表列齐全时脚本不执行回填，返回 `no legacy table; no changes`，该结果不能替代首次迁移校验。缺少源表且目标结构不完整时需要恢复备份。

验证新版本并保留备份后可以移走旧表。恢复写入后旧表不再更新，回退必须同步最新摘要。

[摘要重建](examples/rebuild_message_summary_heads.sql) 从有效消息和可见名单重新计算摘要。它在替换前检查提交头、消息序号和撤回原位置，异常时中止并保留原摘要。无引用的系统提示使用自己的位置。重建不修复提交水位或计数，不能替代迁移。重建后按上文处理缓存和同步变化。

2026-12-26本机swallow-dev的chat库已执行schema_wallet.sql和schema_scheduler.sql，并通过backfill_wallet_users.sql为100007个有效用户补齐钱包/支付安全记录；117条已注销用户未开户。重跑新增0/0，原用户表数据保留。此记录只针对本机库，不能当作其他环境已部署。实施完整度另见[scripts/wallet审查](../wallet/implementation_audit.md)。

新建群默认允许搜索。已有库执行 `migrations/202612270001_group_search_default.sql` 将 group_config.search_enabled 的列默认值改为1；迁移不修改已有群的配置值。新库使用更新后的 schema_group.sql，群服务建群时也显式写入1。

部署黑名单会话隐藏时，停止 friend 写入器并备份受影响的 user_conversation 后执行 `migrations/202612270002_blocked_conversation_visibility.sql`。脚本仅将已有有效黑名单对应、仍在列表中的操作者私聊项移除，并同事务推进 state_ver、登记同步待办；不删除好友关系或消息，不修改已移除项。可重复执行，后续变化由friend事务维护。

部署黑名单通讯录隐藏时，停止friend写入器，备份受影响friend/user_list_state后执行 `migrations/202612270003_blocked_contact_visibility.sql`，为已有黑名单好友推进列表水位和关系ver，让已有增量基线也收到blocked=true。不删除好友、不修改备注或消息；重复执行仅再次发布相同可见性。新发生的拉黑、解除和审批由关系事务维护，无需重跑迁移。
