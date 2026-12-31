-- 设计约定：业务数据正确性由程序校验和事务保证；不使用、不得新增 CONSTRAINT ... CHECK 约束。
-- 主键、唯一索引、NOT NULL和既有外键继续保留；枚举、范围、状态关联及SEQ边界由写入程序负责。
-- MySQL 8.0：消息服务独占 message。初始化会重建本库的消息域表。
-- 完整重置使用reset_all.sql；单独执行本文件不会清理置顶及个人删除等补充表。
-- 禁止跨库 JOIN、外键、跨库事务；conversation/user_conversation 不属于本服务。
-- 本地事务：message + rule + read_state + message_outbox + message_commit_head + message_request_receipt。
-- msg 通过 friend/group 校验成员权限；msg_store 锁定提交水位行，消息与事件 SEQ 独立分配。
-- 撤回清空原正文并写入不计数的提示。提及意图仅保存在消息正文。
-- outbox 的 payload 保存通知元数据，按会话 ID 发布至 CHAT_MSG_STORE。
CREATE DATABASE IF NOT EXISTS `message` DEFAULT CHARACTER SET utf8mb4;
USE `message`;
-- 发号表保留已有预留水位；整体启动清理时由程序与Redis统一重置。

DROP TABLE IF EXISTS `message_request_receipt`;
CREATE TABLE `message_request_receipt` (
  `result_code` int NOT NULL DEFAULT 0 COMMENT '命令终态结果码',
  `result_msg` varchar(512) NOT NULL DEFAULT '' COMMENT '业务拒绝说明',
  `msg_seq` bigint unsigned NOT NULL DEFAULT 0 COMMENT '操作生效位置',
  `srv_msg_id` bigint unsigned NOT NULL DEFAULT 0 COMMENT '关联消息ID',
  `sender_uid` bigint unsigned NOT NULL,
  `operation` varchar(16) CHARACTER SET ascii COLLATE ascii_bin NOT NULL,
  `request_uuid` char(36) CHARACTER SET ascii COLLATE ascii_bin NOT NULL,
  `conv_id` bigint unsigned NOT NULL,
  `request_hash` char(64) CHARACTER SET ascii COLLATE ascii_bin NOT NULL,
  `created_at` timestamp(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3) COMMENT '回执创建时间；旧回执迁移时为迁移时间，不推测原请求时间',
  `expires_ts` bigint unsigned NOT NULL DEFAULT '0' COMMENT '允许清理的最早Unix毫秒时间；0:本数据代次内永久保留；不得自动给旧回执设置过期时间',
  PRIMARY KEY (`sender_uid`,`operation`,`request_uuid`),
  KEY `idx_receipt_expiry` (`expires_ts`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COMMENT='事务请求幂等记录，不保存结果副本';

DROP TABLE IF EXISTS `message_commit_head`;
CREATE TABLE `message_commit_head` (
  `conv_id` bigint unsigned NOT NULL,
  `msg_seq` bigint unsigned NOT NULL DEFAULT 0,
  `event_seq` bigint unsigned NOT NULL DEFAULT 0,
  `total_msg_count` bigint NOT NULL DEFAULT 0 COMMENT '当前有效的公共计数消息总量',
  preview_msg_seq bigint unsigned NOT NULL DEFAULT 0 COMMENT '公共预览消息SEQ，0表示无摘要',
  preview_visible_from_seq bigint unsigned NOT NULL DEFAULT 0 COMMENT '公共预览原始可见位置，撤回时保持不变',
  preview_srv_ts bigint unsigned NOT NULL DEFAULT 0 COMMENT '公共预览服务端时间（Unix毫秒）',
  PRIMARY KEY (`conv_id`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;

DROP TABLE IF EXISTS `message`;
CREATE TABLE `message` (
  `conv_id` bigint unsigned NOT NULL COMMENT '会话ID，统一关联conversation.conv_id',
  `conv_type` tinyint unsigned NOT NULL DEFAULT '0' COMMENT '会话类型快照，与conversation.conv_type一致；0:未确定 1:私聊 2:群聊 3:广播频道；其他类型由会话服务定义',
  `msg_seq` bigint unsigned NOT NULL COMMENT '会话内单调递增SEQ；从1开始，允许空洞，永不复用',
  `srv_msg_id` bigint unsigned NOT NULL COMMENT '服务端雪花消息ID',
  `cli_msg_id` char(36) CHARACTER SET ascii COLLATE ascii_bin DEFAULT NULL COMMENT '客户端UUID幂等号，跨设备唯一且重试不变；系统消息可为NULL',
  `root_seq` bigint unsigned NOT NULL DEFAULT '0' COMMENT '本会话线程根消息SEQ；0:无',
  `reply_seq` bigint unsigned NOT NULL DEFAULT '0' COMMENT '本会话回复目标SEQ；0:无；读取目标须重新鉴权',
  `forward_parent_id` bigint unsigned NOT NULL DEFAULT '0' COMMENT '逐条转发的源srv_msg_id；0:原生消息或合并卡片；非0禁止再次转发',
  `sender_uid` bigint unsigned NOT NULL COMMENT '发送者UID；0:系统',
  `receiver_uid` bigint unsigned NOT NULL DEFAULT '0' COMMENT '私聊接收人UID；群聊/频道为0',
  `sender_platform` tinyint unsigned NOT NULL DEFAULT '0' COMMENT '发送平台，仅作来源信息，不参与幂等键',
  `sender_name` varchar(64) NOT NULL DEFAULT '' COMMENT '发送时昵称快照，支持utf8mb4',
  `sender_avatar` varchar(160) NOT NULL DEFAULT '' COMMENT '发送时头像快照',
  `source` int unsigned NOT NULL DEFAULT '0' COMMENT '消息来源；0:未指定 1:用户消息 2:系统消息',
  `msg_type` int unsigned NOT NULL COMMENT '消息类型；未读策略由消息服务代码定义，发送时保存unread_mode快照',
  `body` mediumtext NOT NULL COMMENT '消息正文/结构化载荷；附件存对象存储，本列仅保存引用',
  `visibility_scope` tinyint unsigned NOT NULL DEFAULT '0' COMMENT '0:全体有权查看的会话成员 1:仅指定用户白名单',
  `unread_mode` tinyint unsigned NOT NULL COMMENT '发送时快照类型策略：0:NONE 1:ALL_VISIBLE 2:SELECTED_VISIBLE，不追溯配置变更',
  `status` tinyint unsigned NOT NULL DEFAULT '0' COMMENT '0:正常 1:撤回；撤回后不可读取正文且不计未读',
  `sent_ts` bigint unsigned NOT NULL DEFAULT '0' COMMENT '客户端发送时间，毫秒，不作为排序或授权依据',
  `srv_ts` bigint unsigned NOT NULL COMMENT '服务端消息时间，毫秒；会话内以SEQ排序',
  `ref_seq` bigint unsigned NOT NULL DEFAULT '0' COMMENT '引用序号；0:无；操作提示关联的目标消息SEQ',
  `change_seq` bigint unsigned NOT NULL DEFAULT '0' COMMENT '该消息最近变更的事件版本，客户端按此去重/防旧版本覆盖',
  `updated_ts` bigint unsigned NOT NULL DEFAULT '0' COMMENT '编辑/撤回时间，毫秒，仅作展示，不用作同步游标',
  `deleted_ts` bigint unsigned NOT NULL DEFAULT '0' COMMENT '全局逻辑删除时间，毫秒；0:未删除',
  PRIMARY KEY (`conv_id`,`msg_seq`),
  UNIQUE KEY `uniq_srv_msg_id` (`srv_msg_id`),
  KEY `idx_scope_history` (`conv_id`,`visibility_scope`,`status`,`deleted_ts`,`msg_seq`),
  KEY `idx_public_history` (`conv_id`,`visibility_scope`,`deleted_ts`,`msg_seq`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COMMENT='共享消息正文，每条消息仅存一份';

DROP TABLE IF EXISTS `message_user_rule`;
CREATE TABLE `message_user_rule` (
  `conv_id` bigint unsigned NOT NULL COMMENT '会话ID',
  `msg_seq` bigint unsigned NOT NULL COMMENT '消息SEQ',
  `uid` bigint unsigned NOT NULL COMMENT '指定用户UID；规则本身不授予会话访问权',
  `is_unread_target` tinyint unsigned NOT NULL DEFAULT '0' COMMENT '0:非指定计数成员 1:指定计数成员；仅在SELECTED_VISIBLE且消息可见时生效',
  PRIMARY KEY (`conv_id`,`msg_seq`,`uid`),
  KEY `idx_user_messages` (`uid`,`conv_id`,`msg_seq`,`is_unread_target`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COMMENT='消息可见白名单及稀疏指定计数名单，不是投递/未读流水';

DROP TABLE IF EXISTS `message_outbox`;
CREATE TABLE `message_outbox` (
  `payload` json DEFAULT NULL COMMENT 'MQ通知元数据，含会话ID，不含消息正文',
  `event_id` bigint unsigned NOT NULL COMMENT '业务生成的全局事件ID；下游幂等键',
  `stream_type` tinyint unsigned NOT NULL COMMENT '1:会话事件 4:个人操作结果及同步通知',
  `stream_id` bigint unsigned NOT NULL COMMENT '会话事件使用会话ID，个人事件使用用户UID',
  `event_seq` bigint unsigned NOT NULL COMMENT '会话事件为流内递增序号；个人通知复用event_id，不表示顺序',
  `delivery_status` tinyint unsigned NOT NULL DEFAULT '0' COMMENT '0:待投递/租约中 1:已投递 2:暂停并告警，禁止静默丢弃',
  `available_ts` bigint unsigned NOT NULL DEFAULT '0' COMMENT '下次可抢占时间；持租约时为租约到期时间，毫秒',
  `claim_token` binary(16) DEFAULT NULL COMMENT '每次抢占生成的新UUID；完成/重试必须携带此token防旧worker回写',
  `attempts` int unsigned NOT NULL DEFAULT '0' COMMENT '抢占尝试次数',
  `created_ts` bigint unsigned NOT NULL COMMENT '创建时间，毫秒',
  `acked_ts` bigint unsigned NOT NULL DEFAULT '0' COMMENT 'Kafka确认时间，毫秒，不表示客户端已读',
  PRIMARY KEY (`event_id`),
  UNIQUE KEY `uniq_stream_event` (`stream_type`,`stream_id`,`event_seq`),
  KEY `idx_dispatch` (`delivery_status`,`available_ts`,`event_id`),
  KEY `idx_acked_cleanup` (`delivery_status`,`acked_ts`,`event_id`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COMMENT='事务outbox，至少一次投递，可重试和租约恢复';

DROP TABLE IF EXISTS `service_state`;
CREATE TABLE `service_state` (
  `id` tinyint unsigned NOT NULL,
  `epoch` varchar(64) NOT NULL COMMENT '两服务共同的数据代次；仅协调初始化时重置，服务进程重启不变',
  `schema_ver` int unsigned NOT NULL DEFAULT '17',
  PRIMARY KEY (`id`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;

-- 列表未读为共享总数减个人存储基线，公共撤回后可能少算，已读推进时重新计算。
-- 正文仅一份；发送去重由MySQL message_request_receipt持久化，独立于正文保留。
DROP TABLE IF EXISTS `message_read_state`;
CREATE TABLE `message_read_state` (
  `conv_id` bigint unsigned NOT NULL,
  `uid` bigint unsigned NOT NULL,
  `read_seq` bigint unsigned NOT NULL DEFAULT '0',
  `state_ver` bigint unsigned NOT NULL DEFAULT '0',
  `has_deletes` tinyint unsigned NOT NULL DEFAULT 0 COMMENT '本人是否有删除记录',
  `msg_count` bigint NOT NULL DEFAULT 0 COMMENT '成员存储基线，含本人、定向和个人删除，允许为负',
  preview_msg_seq bigint unsigned NOT NULL DEFAULT 0 COMMENT '个人定向预览消息SEQ，0表示无摘要',
  preview_visible_from_seq bigint unsigned NOT NULL DEFAULT 0 COMMENT '个人定向预览原始可见位置，撤回时保持不变',
  preview_srv_ts bigint unsigned NOT NULL DEFAULT 0 COMMENT '个人定向预览服务端时间（Unix毫秒）',
  PRIMARY KEY (`conv_id`,`uid`),
  KEY `idx_read_position` (`conv_id`,`read_seq`),
  KEY `idx_user_state_versions` (`uid`,`conv_id`,`state_ver`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COMMENT='消息域权威已读水位及个人操作版本，首次操作惰性创建';

-- high_watermark 是已预留的序号上界，不是最后一条消息的序号。
CREATE TABLE IF NOT EXISTS `seq_namespaces` (
  `namespace` varchar(128) NOT NULL,
  `mode` varchar(6) NOT NULL,
  `block_size` bigint NOT NULL,
  PRIMARY KEY (`namespace`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_bin;

CREATE TABLE IF NOT EXISTS `seq_counters` (
  `namespace` varchar(128) NOT NULL,
  `conv_id` bigint unsigned NOT NULL,
  `high_watermark` bigint NOT NULL,
  `updated_at` timestamp(6) NOT NULL DEFAULT CURRENT_TIMESTAMP(6),
  PRIMARY KEY (`namespace`,`conv_id`),
  CONSTRAINT `fk_seq_counter_namespace` FOREIGN KEY (`namespace`) REFERENCES `seq_namespaces` (`namespace`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_bin;

-- 同步索引表（与源表同库，源写入方必须同事务写pending）。
-- BEGIN GENERATED schema_conversation_sync.sql
-- 本脚本只创建缺失的同步索引表，可用于chat或message库；不删除业务数据。
CREATE TABLE IF NOT EXISTS conversation_sync_clock (
 id tinyint unsigned NOT NULL COMMENT '单例索引时钟，固定1',
 state_id char(36) CHARACTER SET ascii COLLATE ascii_bin NOT NULL COMMENT '索引代次，重建索引时必须更换',
 revision bigint unsigned NOT NULL DEFAULT 0 COMMENT '已提交的索引批次水位，不使用源事务自增ID作为游标',
 PRIMARY KEY(id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COMMENT='同步索引已提交水位';
INSERT IGNORE INTO conversation_sync_clock(id,state_id,revision) VALUES(1,UUID(),0);
CREATE TABLE IF NOT EXISTS conversation_sync_pending (
 uid bigint unsigned NOT NULL COMMENT '0为共享变化，正数为操作者个人变化',
 conv_id bigint unsigned NOT NULL COMMENT '变化会话；同一所有者和会话的待处理变化合并',
 enqueued_at timestamp(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3) COMMENT '首次登记时间，合并变化不刷新',
 PRIMARY KEY(uid,conv_id),
 KEY idx_pending_age(enqueued_at,uid,conv_id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COMMENT='与源业务同事务提交的合并式outbox';
CREATE TABLE IF NOT EXISTS conversation_sync_change (
 uid bigint unsigned NOT NULL COMMENT '0为共享索引，正数为本人状态索引',
 conv_id bigint unsigned NOT NULL COMMENT '会话ID；只保存最近变化位置，不复制列表详情',
 revision bigint unsigned NOT NULL COMMENT '索引器事务分配的批次水位',
 PRIMARY KEY(uid,conv_id),
 KEY idx_owner_revision(uid,revision,conv_id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COMMENT='共享变化及个人变化的范围查询索引';
-- END GENERATED schema_conversation_sync.sql

DROP TABLE IF EXISTS `message_change`;
CREATE TABLE `message_change` (
 `conv_id` bigint unsigned NOT NULL COMMENT '会话ID',
 `owner_uid` bigint unsigned NOT NULL COMMENT '受众；0共享，其他为本人',
 `event_seq` bigint unsigned NOT NULL COMMENT '已提交事件SEQ',
 `msg_seq` bigint unsigned NOT NULL COMMENT '变化消息位置',
 `created` tinyint unsigned NOT NULL DEFAULT 0 COMMENT '是否新建位置；隐藏新消息不使旧缓存失效',
 PRIMARY KEY (`conv_id`,`owner_uid`,`event_seq`,`msg_seq`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COMMENT='可恢复消息变化位置，不保存正文';
