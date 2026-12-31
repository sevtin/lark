-- 设计约定：业务数据正确性由程序校验和事务保证；不使用、不得新增 CONSTRAINT ... CHECK 约束。
-- 主键、唯一索引、NOT NULL和既有外键继续保留；枚举、范围、状态关联及SEQ边界由写入程序负责。
-- MySQL 8.0：消息关系属于消息服务，不复制消息正文，不建立跨库外键。
-- 已读继续使用message_read_state；个人清空继续使用现有clear_seq，不逐条写删除记录。
-- reader_list以read_seq覆盖目标SEQ判定，并校验目标消息的成员资格、可见名单及历史边界。
-- 首次个人删除在同一事务更新 message_read_state 的版本、删除标记及成员计数。
-- 撤回根据 (conv_id, msg_seq) 查找已删除成员，避免重复抵扣。
-- 个人删除不得复用全局消息删除事件；置顶/取消置顶也需扩展同步协议。此脚本仅定义关系表，不修改现有事件协议或查询。
USE `message`;

CREATE TABLE IF NOT EXISTS `message_pin` (
  `pin_id` bigint unsigned NOT NULL COMMENT '消息置顶ID，雪花ID',
  `conv_id` bigint unsigned NOT NULL COMMENT '所属会话ID',
  `msg_seq` bigint unsigned NOT NULL COMMENT '消息SEQ，与conv_id共同定位本库message',
  `operator_uid` bigint unsigned NOT NULL COMMENT '最近置顶/取消置顶的操作人UID',
  `pinned_ts` bigint unsigned NOT NULL DEFAULT '0' COMMENT '最近置顶时间，毫秒',
  `created_ts` bigint unsigned NOT NULL DEFAULT '0' COMMENT '首次创建时间，毫秒',
  `updated_ts` bigint unsigned NOT NULL DEFAULT '0' COMMENT '更新时间，毫秒',
  `deleted_ts` bigint unsigned NOT NULL DEFAULT '0' COMMENT '取消置顶时间，毫秒；0:置顶中',
  PRIMARY KEY (`pin_id`),
  UNIQUE KEY `uniq_conv_message` (`conv_id`,`msg_seq`),
  KEY `idx_conv_pins` (`conv_id`,`deleted_ts`,`pin_id`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COMMENT='会话共享置顶消息；重新置顶更新原记录，查询仍须检查消息可见性';

CREATE TABLE IF NOT EXISTS `message_user_delete` (
  `conv_id` bigint unsigned NOT NULL COMMENT '所属会话ID',
  `uid` bigint unsigned NOT NULL COMMENT '删除操作人UID，仅影响本人',
  `msg_seq` bigint unsigned NOT NULL COMMENT '被删除的消息SEQ',
  `created_ts` bigint unsigned NOT NULL DEFAULT '0' COMMENT '删除操作时间，毫秒；记录存在即对本人隐藏，不提供软删除恢复',
  PRIMARY KEY (`conv_id`,`uid`,`msg_seq`),
  KEY `idx_deleted_message` (`conv_id`,`msg_seq`,`uid`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COMMENT='个人单条消息删除标记，不删除共享正文、不影响其他成员';
