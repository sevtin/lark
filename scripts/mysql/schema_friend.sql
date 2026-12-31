-- 设计约定：业务数据正确性由程序校验和事务保证；不使用、不得新增 CONSTRAINT ... CHECK 约束。
-- 主键、唯一索引、NOT NULL和既有外键继续保留；枚举、范围、状态关联及SEQ边界由写入程序负责。
-- MySQL 8.0：好友关系属于会话服务，与conversation同库；不建立跨库外键。
-- friend.remark是好友备注的权威来源；私聊user_conversation.remark为查询投影，备注变更同事务更新，列表不回查friend。
-- 软删除保留双方备注；物理清理friend前清空对应私聊投影。建立私聊时在同一用户好友state锁内初始化投影。
-- 双向好友由两条有向关系表示，接受申请时与申请状态在同一事务写入。
-- 拉黑独立于好友关系，允许拉黑非好友；删除好友不解除拉黑。
-- 关系恢复时更新原记录，申请记录保留历史；所有主键均为服务端生成的雪花ID。
-- 审批须以status=0做CAS；重复/交叉申请按规范化用户对串行处理，检查双向拉黑及用户好友策略。
-- 已过期申请须先置status=4再重新申请；expires_ts本身不会自动释放待处理唯一键。
-- 删除好友在同一事务失效双方关系；好友备注始终只由所属用户维护。
-- conv_id关联双方的唯一私聊；0表示尚未建立，不因添加好友强制创建会话。
-- 建立关联时校验conversation.conv_type=1及双方UID，双向好友行使用相同conv_id，并按好友写入规则维护ver。
-- 好友增量直接按(uid,ver,friend_uid)读取，包含deleted_ts非0的删除墓碑，不再写好友变更日志。
-- 增删好友、修改备注及资料刷新须先锁user_list_state(uid,1)，同事务递增ver并赋给friend.ver。
-- 每个关系变更独立分配版本；双向操作按UID升序锁双方state，版本不使用时间戳或关系ID。
-- 删除墓碑清理须同事务推进对应state.floor_ver；恢复原记录时使用新版本，不能复用旧ver。
USE `chat`;

CREATE TABLE IF NOT EXISTS `friend` (
  `relation_id` bigint unsigned NOT NULL COMMENT '好友关系ID，雪花ID',
  `uid` bigint unsigned NOT NULL COMMENT '所属用户UID',
  `friend_uid` bigint unsigned NOT NULL COMMENT '好友UID，不允许等于uid',
  `conv_id` bigint unsigned NOT NULL DEFAULT '0' COMMENT '双方私聊会话ID，关联conversation.conv_id；0:尚未建立私聊',
  `remark` varchar(64) NOT NULL DEFAULT '' COMMENT '本人设置的好友备注，不同步对方',
  `source` tinyint unsigned NOT NULL DEFAULT '0' COMMENT '添加来源；0:未知 1:账户ID 2:手机号 3:群聊 4:名片',
  `ver` bigint unsigned NOT NULL DEFAULT '0' COMMENT '本关系最近变更的user_list_state(uid,1).ver；0:存量全量基线，在线变更必须分配正版本',
  `created_ts` bigint unsigned NOT NULL DEFAULT '0' COMMENT '首次建立关系时间，毫秒',
  `updated_ts` bigint unsigned NOT NULL DEFAULT '0' COMMENT '更新时间，毫秒',
  `deleted_ts` bigint unsigned NOT NULL DEFAULT '0' COMMENT '删除时间，毫秒；0:有效好友',
  PRIMARY KEY (`relation_id`),
  UNIQUE KEY `uniq_uid_friend` (`uid`,`friend_uid`),
  KEY `idx_uid_friends` (`uid`,`deleted_ts`,`relation_id`),
  KEY `idx_uid_ver` (`uid`,`ver`,`friend_uid`),
  KEY `idx_uid_conv` (`uid`,`conv_id`),
  KEY `idx_friend_owners` (`friend_uid`,`deleted_ts`,`uid`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COMMENT='用户有向好友关系及个人备注';

CREATE TABLE IF NOT EXISTS `user_block` (
  `block_id` bigint unsigned NOT NULL COMMENT '黑名单关系ID，雪花ID',
  `uid` bigint unsigned NOT NULL COMMENT '拉黑操作人UID',
  `blocked_uid` bigint unsigned NOT NULL COMMENT '被拉黑用户UID，不允许等于uid',
  `created_ts` bigint unsigned NOT NULL DEFAULT '0' COMMENT '首次拉黑时间，毫秒',
  `updated_ts` bigint unsigned NOT NULL DEFAULT '0' COMMENT '更新时间，毫秒',
  `deleted_ts` bigint unsigned NOT NULL DEFAULT '0' COMMENT '解除拉黑时间，毫秒；0:拉黑中',
  PRIMARY KEY (`block_id`),
  UNIQUE KEY `uniq_uid_blocked` (`uid`,`blocked_uid`),
  KEY `idx_uid_blocks` (`uid`,`deleted_ts`,`block_id`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COMMENT='用户有向黑名单，不依赖好友关系';

CREATE TABLE IF NOT EXISTS `friend_request` (
  `request_id` bigint unsigned NOT NULL COMMENT '好友申请ID，雪花ID',
  `sender_uid` bigint unsigned NOT NULL COMMENT '申请人UID',
  `receiver_uid` bigint unsigned NOT NULL COMMENT '接收人UID，不允许等于sender_uid',
  `request_msg` varchar(255) NOT NULL DEFAULT '' COMMENT '申请说明',
  `source` tinyint unsigned NOT NULL DEFAULT '0' COMMENT '添加来源，与friend.source一致',
  `status` tinyint unsigned NOT NULL DEFAULT '0' COMMENT '0:待处理 1:已同意 2:已拒绝 3:已撤销 4:已过期',
  `handler_uid` bigint unsigned NOT NULL DEFAULT '0' COMMENT '处理人UID；0:未处理或系统处理',
  `handle_msg` varchar(255) NOT NULL DEFAULT '' COMMENT '处理说明',
  `handled_ts` bigint unsigned NOT NULL DEFAULT '0' COMMENT '处理时间，毫秒；0:未处理',
  `expires_ts` bigint unsigned NOT NULL DEFAULT '0' COMMENT '申请到期时间，毫秒；0:不过期',
  `created_ts` bigint unsigned NOT NULL DEFAULT '0' COMMENT '申请时间，毫秒',
  `updated_ts` bigint unsigned NOT NULL DEFAULT '0' COMMENT '更新时间，毫秒',
  `deleted_ts` bigint unsigned NOT NULL DEFAULT '0' COMMENT '全局删除时间，毫秒；0:未删除，不用于单方隐藏申请',
  `pending_flag` tinyint unsigned GENERATED ALWAYS AS (IF(`status`=0 AND `deleted_ts`=0,1,NULL)) STORED COMMENT '待处理唯一标记；已处理为NULL，允许保留多次申请历史',
  PRIMARY KEY (`request_id`),
  UNIQUE KEY `uniq_pending_pair` (`sender_uid`,`receiver_uid`,`pending_flag`),
  KEY `idx_received_requests` (`receiver_uid`,`deleted_ts`,`status`,`created_ts`,`request_id`),
  KEY `idx_sent_requests` (`sender_uid`,`deleted_ts`,`status`,`created_ts`,`request_id`),
  KEY `idx_expiring_requests` (`status`,`expires_ts`,`request_id`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COMMENT='好友申请及处理记录，同方向只允许一条待处理申请';
