-- 在已有 chat 库执行一次；只建表，不回写或删除业务数据。
USE `chat`;

CREATE TABLE IF NOT EXISTS `conversation_public_activity` (
  `conv_id` bigint unsigned NOT NULL COMMENT '会话ID',
  `source_epoch` varchar(64) NOT NULL COMMENT 'message 数据代次',
  `msg_seq` bigint unsigned NOT NULL DEFAULT 0 COMMENT '已投影的消息提交水位',
  `event_seq` bigint unsigned NOT NULL DEFAULT 0 COMMENT '已投影的消息事件水位',
  `preview_msg_seq` bigint unsigned NOT NULL DEFAULT 0 COMMENT '公共预览消息SEQ',
  `preview_visible_from_seq` bigint unsigned NOT NULL DEFAULT 0 COMMENT '公共预览原始可见位置',
  `preview_srv_ts` bigint unsigned NOT NULL DEFAULT 0 COMMENT '公共预览服务端时间，Unix毫秒',
  `refreshed_ts` bigint unsigned NOT NULL DEFAULT 0 COMMENT '最近从message读取权威源的时间，Unix毫秒',
  PRIMARY KEY (`conv_id`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COMMENT='message公共活动异步投影，不授予访问权';

CREATE TABLE IF NOT EXISTS `conversation_personal_activity` (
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
  PRIMARY KEY (`uid`,`conv_id`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COMMENT='message个人活动异步投影；空行表示该用户已完成惰性回填';
