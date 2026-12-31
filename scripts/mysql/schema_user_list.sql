-- 设计约定：业务数据正确性由程序校验和事务保证；不使用、不得新增 CONSTRAINT ... CHECK 约束。
-- 主键、唯一索引、NOT NULL和既有外键继续保留；枚举、范围、状态关联及SEQ边界由写入程序负责。
-- MySQL 8.0：好友列表及用户群列表的增量同步，属于会话服务。
-- 先执行会话、好友、群初始化/补充脚本；本脚本只新增表，不重建已有数据。
-- state_id/change_id为服务端雪花ID；ver为事务内按用户、列表类型递增的同步序号。
-- 所有关系写入必须先锁定对应state行；好友直接更新friend.ver，群列表直接更新user_conversation.group_ver，与ver同事务提交。
-- 多用户操作按(uid,list_type)升序锁定所有state行，防止相互加好友时反向加锁。
-- 不使用时间戳、雪花ID或自增ID作为同步游标；不复用user_conversation.state_ver。
USE `chat`;

CREATE TABLE IF NOT EXISTS `user_list_state` (
  `state_id` bigint unsigned NOT NULL COMMENT '同步状态ID，雪花ID；重建同步流时重新生成，作为游标代次',
  `uid` bigint unsigned NOT NULL COMMENT '所属用户UID，也是分片路由键',
  `list_type` tinyint unsigned NOT NULL COMMENT '列表类型；1:好友 2:参加的群，不包含私聊及隐藏会话状态',
  `ver` bigint unsigned NOT NULL DEFAULT '0' COMMENT '最新已提交变更版本；在持有本行排他锁的事务中递增',
  `floor_ver` bigint unsigned NOT NULL DEFAULT '0' COMMENT '增量有效下界；好友已清理墓碑的版本上界，群已清理墓碑版本的上界；cursor小于此值必须重新全量',
  `created_ts` bigint unsigned NOT NULL DEFAULT '0' COMMENT '创建时间，毫秒',
  `updated_ts` bigint unsigned NOT NULL DEFAULT '0' COMMENT '最近变更或清理时间，毫秒，不作为同步游标',
  PRIMARY KEY (`state_id`),
  UNIQUE KEY `uniq_uid_list` (`uid`,`list_type`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COMMENT='用户列表同步水位，一人每类列表一条，无逐设备确认状态';

CREATE TABLE IF NOT EXISTS `user_list_change` (
  `change_id` bigint unsigned NOT NULL COMMENT '列表变更ID，雪花ID，仅用于唯一标识，不表示提交顺序',
  `uid` bigint unsigned NOT NULL COMMENT '所属用户UID，与state及业务关系位于同一分片',
  `list_type` tinyint unsigned NOT NULL COMMENT '列表类型；1:好友 2:参加的群；仅兼容旧日志，新同步不读写本表',
  `ver` bigint unsigned NOT NULL COMMENT '本用户本列表的递增版本，与state.ver在同一事务写入',
  `object_id` bigint unsigned NOT NULL COMMENT '同步对象；群为conv_id，旧好友日志为friend_uid，不使用关系记录ID',
  `op` tinyint unsigned NOT NULL COMMENT '变更类型；1:新增/修改/资料刷新 2:删除；读取时须重查当前关系，不能盲目重放旧操作',
  `source_id` bigint unsigned DEFAULT NULL COMMENT '上游事件雪花ID；直接关系写入可为NULL，异步资料通知用于重试去重',
  `created_ts` bigint unsigned NOT NULL DEFAULT '0' COMMENT '记录时间，毫秒，仅作保留策略参考，不作为排序依据',
  PRIMARY KEY (`change_id`),
  UNIQUE KEY `uniq_uid_ver` (`uid`,`list_type`,`ver`),
  UNIQUE KEY `uniq_source_object` (`uid`,`list_type`,`source_id`,`object_id`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COMMENT='旧版列表同步日志，仅兼容存量；新好友及群列表同步不读写';
