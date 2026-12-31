-- 设计约定：业务数据正确性由程序校验和事务保证；不使用、不得新增 CONSTRAINT ... CHECK 约束。
-- 主键、唯一索引、NOT NULL和既有外键继续保留；枚举、范围、状态关联及SEQ边界由写入程序负责。
-- MySQL 8.0：会话表属于 chat 库，与用户、好友、群和列表表共库。初始化会重建本库的会话域表。
-- 完整重置使用reset_all.sql；单独执行本文件不会清理好友、群配置及列表同步等补充表。
-- 草稿由App本机保存，不入库、不做多端同步。
-- 本库只维护会话、成员、免打扰/文件夹等个人状态。
-- 消息SEQ/正文/白名单及成员计数属于message；不在本库保存权威未读数或消息摘要。
-- 列表由网关经HTTP组合；已读水位及未读累计计数全部归消息服务，发送/已读/撤回均为消息库本地事务。
-- 无分布式事务：消息发送成功不依赖会话库写入；跨服务不可用时返回503，保留原UUID重试。
CREATE DATABASE IF NOT EXISTS `chat` DEFAULT CHARACTER SET utf8mb4;
USE `chat`;

DROP TABLE IF EXISTS `conversation`;
CREATE TABLE `conversation` (
  `conv_id` bigint unsigned NOT NULL AUTO_INCREMENT COMMENT '会话ID，MySQL自增，从100000开始',
  `creator_uid` bigint unsigned NOT NULL COMMENT '最初创建者UID，转让群主时不变',
  `conv_type` tinyint unsigned NOT NULL COMMENT '1:私聊（含收藏消息） 2:群聊 3:广播频道',
  `conv_status` tinyint unsigned NOT NULL DEFAULT '0' COMMENT '0:正常 1:关闭（禁止发送）',
  `private_uid_low` bigint unsigned DEFAULT NULL COMMENT '私聊双方较小UID；收藏消息时双方相同；其他类型为NULL',
  `private_uid_high` bigint unsigned DEFAULT NULL COMMENT '私聊双方较大UID；收藏消息时与private_uid_low相同；其他类型为NULL',
  `permissions` bigint unsigned NOT NULL DEFAULT '0' COMMENT '成员权限位图',
  `avatar` varchar(160) NOT NULL DEFAULT '' COMMENT '群/频道共享头像；私聊展示头像取对方资料',
  `conv_name` varchar(128) NOT NULL DEFAULT '' COMMENT '群/频道标题；私聊展示名取对方资料或联系人备注',
  `about` varchar(255) NOT NULL DEFAULT '' COMMENT '群/频道简介',
  `clear_seq` bigint unsigned NOT NULL DEFAULT '0' COMMENT '全群清空历史的截止SEQ，含该序号；0:未清空；仅递增，可见范围还受成员min_visible_seq及个人clear_seq限制',
  `member_count` int unsigned NOT NULL DEFAULT '0' COMMENT '会话有效成员数缓存，统计member_status=0的成员，由成员变更事务维护；普通私聊2人，收藏消息1人',
  `member_ver` bigint unsigned NOT NULL DEFAULT '0' COMMENT '群会话成员加入/移除/退出时ver自增',
  `sync_ver` bigint unsigned NOT NULL DEFAULT '1' COMMENT '共享资料版本，本行更新同语句递增；消息变化使用消息域event_seq',
  `created_ts` bigint unsigned NOT NULL DEFAULT '0' COMMENT '创建时间，毫秒',
  `updated_ts` bigint unsigned NOT NULL DEFAULT '0' COMMENT '共享会话资料或状态更新时间，Unix毫秒',
  `deleted_ts` bigint unsigned NOT NULL DEFAULT '0' COMMENT '全局删除时间，毫秒；0:未删除',
  PRIMARY KEY (`conv_id`),
  UNIQUE KEY `uniq_private_pair` (`private_uid_low`,`private_uid_high`),
  KEY `idx_creator` (`creator_uid`,`deleted_ts`,`conv_id`)
) ENGINE=InnoDB AUTO_INCREMENT=100000 DEFAULT CHARSET=utf8mb4 COMMENT='共享会话信息';

DROP TABLE IF EXISTS `conversation_member`;
CREATE TABLE `conversation_member` (
  `conv_id` bigint unsigned NOT NULL COMMENT '会话ID',
  `member_uid` bigint unsigned NOT NULL COMMENT '成员UID',
  `join_ver` bigint unsigned NOT NULL DEFAULT 0 COMMENT '最近加入时的成员版本',
  `alias` varchar(64) NOT NULL DEFAULT '' COMMENT '成员在群内的昵称',
  `role` tinyint unsigned NOT NULL DEFAULT '0' COMMENT '0:普通成员 1:管理员 2:群主/频道主',
  `member_status` tinyint unsigned NOT NULL DEFAULT '0' COMMENT '0:有效 1:主动退出 2:被移除 3:封禁加入',
  `admin_rights` bigint unsigned NOT NULL DEFAULT '0' COMMENT '管理员允许权限位图，仅管理员角色使用',
  `banned_rights` bigint unsigned NOT NULL DEFAULT '0' COMMENT '普通成员额外禁止权限位图，与免打扰无关',
  `banned_until_ts` bigint unsigned NOT NULL DEFAULT '0' COMMENT '额外禁止权限到期时间，毫秒；0:永久；仅作用于banned_rights',
  `join_source` tinyint unsigned NOT NULL DEFAULT '0' COMMENT '0:创建 1:邀请 2:邀请链接 3:公开加入 4:申请批准',
  `inviter_uid` bigint unsigned NOT NULL DEFAULT '0' COMMENT '邀请人UID；0:无',
  `joined_ts` bigint unsigned NOT NULL DEFAULT '0' COMMENT '最近加入时间，毫秒',
  `left_ts` bigint unsigned NOT NULL DEFAULT '0' COMMENT '最近退出/移除/封禁时间，毫秒；有效成员为0',
  `min_visible_seq` bigint unsigned NOT NULL DEFAULT '0' COMMENT '可见历史的最小SEQ，含该序号；0:从最早消息可见',
  `clear_seq` bigint unsigned NOT NULL DEFAULT '0' COMMENT '本人清空历史的截止SEQ，含该序号；0:未清空',
  `member_ver` bigint unsigned NOT NULL DEFAULT '0' COMMENT '该成员最近变更对应的conversation.member_ver',
  `created_ts` bigint unsigned NOT NULL DEFAULT '0' COMMENT '首次建立关系时间，毫秒',
  `updated_ts` bigint unsigned NOT NULL DEFAULT '0' COMMENT '关系更新时间，毫秒',
  PRIMARY KEY (`conv_id`,`member_uid`),
  KEY `idx_conv_members` (`conv_id`,`member_status`,`member_uid`),
  KEY `idx_conv_role` (`conv_id`,`member_status`,`role`,`member_uid`),
  KEY `idx_conv_member_ver` (`conv_id`,`member_ver`,`member_uid`,`member_status`),
  KEY `idx_member_approval` (`member_uid`,`member_status`,`role`,`conv_id`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COMMENT='按conv_id分表的成员关系，一人一条，重新加入更新原记录';

DROP TABLE IF EXISTS `user_conversation`;
CREATE TABLE `user_conversation` (
  `uid` bigint unsigned NOT NULL COMMENT '所属用户UID',
  `conv_id` bigint unsigned NOT NULL COMMENT '会话ID',
  `conv_type` tinyint unsigned NOT NULL DEFAULT '0' COMMENT '会话类型投影，与conversation一致；0:待回填 1:私聊 2:群聊 3:频道',
  `group_ver` bigint unsigned NOT NULL DEFAULT '0' COMMENT '本行最近群列表变更对应user_list_state(uid,2).ver；独立于state_ver；0:存量基线或已清理墓碑',
  `removed_ts` bigint unsigned NOT NULL DEFAULT '0' COMMENT '个人列表移除时间，毫秒；0:在列表中；删除好友、本人拉黑、退群或群关闭等置正数，与deleted_ts独立',
  `remark` varchar(64) NOT NULL DEFAULT '' COMMENT '私聊为friend.remark的冗余投影，好友备注变更同事务同步；群/频道为本人独立备注；空表示未设置',
  `member_status` tinyint unsigned NOT NULL DEFAULT '0' COMMENT '成员状态，与conversation_member同步；0:有效 1:主动退出 2:被移除 3:封禁加入',
  `role` tinyint unsigned NOT NULL DEFAULT '0' COMMENT '成员角色，与conversation_member同步；0:普通成员 1:管理员 2:群主/频道主',
  `min_visible_seq` bigint unsigned NOT NULL DEFAULT '0' COMMENT '可见历史最小SEQ，与conversation_member同步；列表读取不回查成员分表',
  `clear_seq` bigint unsigned NOT NULL DEFAULT '0' COMMENT '本人清空历史截止SEQ，与conversation_member同步',
  `state_ver` bigint unsigned NOT NULL DEFAULT '0' COMMENT '个人会话行版本，每次有效操作递增；设置按期望版本CAS；已读另存消息库',
  `unread_mark` tinyint unsigned NOT NULL DEFAULT '0' COMMENT '手动标为未读；独立于已读游标和未读数',
  `mute_until_ts` bigint unsigned NOT NULL DEFAULT '0' COMMENT '免打扰截止时间，毫秒；0:关闭 18446744073709551615:永久',
  `folder_id` tinyint unsigned NOT NULL DEFAULT '0' COMMENT '0:主列表 1:归档；自定义筛选文件夹另建多对多关系',
  `pinned_order` int unsigned NOT NULL DEFAULT '0' COMMENT '当前文件夹内置顶顺序；0:未置顶；正数越小越靠前',
  `hidden_seq` bigint unsigned NOT NULL DEFAULT '0' COMMENT '移除个人会话时的共享SEQ水位；之后有可见新消息则读取时重新显示',
  `created_ts` bigint unsigned NOT NULL DEFAULT '0' COMMENT '首次创建个人会话时间，毫秒',
  `updated_ts` bigint unsigned NOT NULL DEFAULT '0' COMMENT '个人会话状态更新时间，毫秒',
  `deleted_ts` bigint unsigned NOT NULL DEFAULT '0' COMMENT '仅从本人会话列表移除的时间，毫秒；0:显示',
  PRIMARY KEY (`uid`,`conv_id`),
  KEY `idx_user_list_versions` (`uid`,`member_status`,`removed_ts`,`conv_id`,`state_ver`),
  KEY `idx_user_conversations` (`uid`,`member_status`,`conv_id`,`min_visible_seq`,`clear_seq`,`role`),
  KEY `idx_user_group_ver` (`uid`,`conv_type`,`group_ver`,`conv_id`),
  KEY `idx_user_group_full` (`uid`,`conv_type`,`removed_ts`,`conv_id`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COMMENT='按uid分表的用户会话列表及个人状态；建立成员关系时必须建行，多端共享';

-- message 库权威摘要的异步投影；公共消息只更新一行，个人消息只更新明确目标。
DROP TABLE IF EXISTS `conversation_public_activity`;
CREATE TABLE `conversation_public_activity` (
  `conv_id` bigint unsigned NOT NULL COMMENT '会话ID',
  `source_epoch` varchar(64) NOT NULL COMMENT 'message 数据代次',
  `msg_seq` bigint unsigned NOT NULL DEFAULT 0 COMMENT '已投影的消息提交水位',
  `event_seq` bigint unsigned NOT NULL DEFAULT 0 COMMENT '已投影的消息事件水位',
  `preview_msg_seq` bigint unsigned NOT NULL DEFAULT 0 COMMENT '公共预览消息SEQ',
  `preview_visible_from_seq` bigint unsigned NOT NULL DEFAULT 0 COMMENT '公共预览原始可见位置',
  `preview_srv_ts` bigint unsigned NOT NULL DEFAULT 0 COMMENT '公共预览服务端时间，Unix毫秒',
  `refreshed_ts` bigint unsigned NOT NULL DEFAULT 0 COMMENT '最近从message读取权威源的时间，Unix毫秒',
  PRIMARY KEY (`conv_id`),
  KEY `idx_activity_time` (`preview_srv_ts`,`conv_id`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COMMENT='message公共活动异步投影，不授予访问权';

DROP TABLE IF EXISTS `conversation_personal_activity`;
CREATE TABLE `conversation_personal_activity` (
  `uid` bigint unsigned NOT NULL COMMENT '投影所属用户',
  `conv_id` bigint unsigned NOT NULL COMMENT '会话ID',
  `source_epoch` varchar(64) NOT NULL COMMENT 'message 数据代次',
  `source_event_seq` bigint unsigned NOT NULL DEFAULT 0 COMMENT '快照读取时的会话事件水位',
  `source_state_ver` bigint unsigned NOT NULL DEFAULT 0 COMMENT '快照读取时的个人状态版本',
  `has_deletes` tinyint unsigned NOT NULL DEFAULT 0 COMMENT '有个人删除时排序需验证预览',
  `preview_msg_seq` bigint unsigned NOT NULL DEFAULT 0 COMMENT '指定可见预览消息SEQ',
  `preview_visible_from_seq` bigint unsigned NOT NULL DEFAULT 0 COMMENT '指定可见预览原始位置',
  `preview_srv_ts` bigint unsigned NOT NULL DEFAULT 0 COMMENT '指定可见预览时间，Unix毫秒',
  `refreshed_ts` bigint unsigned NOT NULL DEFAULT 0 COMMENT '最近从message读取权威源的时间，Unix毫秒',
  PRIMARY KEY (`uid`,`conv_id`),
  KEY `idx_activity_time` (`uid`,`preview_srv_ts`,`conv_id`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COMMENT='message个人活动异步投影；空行表示该用户已完成惰性回填';

DROP TABLE IF EXISTS `service_state`;
CREATE TABLE `service_state` (
  `id` tinyint unsigned NOT NULL,
  `epoch` varchar(64) NOT NULL COMMENT '两服务共同的数据代次；仅协调初始化时重置，服务进程重启不变',
  `schema_ver` int unsigned NOT NULL DEFAULT '17',
  PRIMARY KEY (`id`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;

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
