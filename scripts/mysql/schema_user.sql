-- 设计约定：业务数据正确性由程序校验和事务保证；不使用、不得新增 CONSTRAINT ... CHECK 约束。
-- 主键、唯一索引、NOT NULL和既有外键继续保留；枚举、范围、状态关联及SEQ边界由写入程序负责。
-- MySQL 8.0：用户表属于 chat 库，与会话、好友、群和列表表共库，初始化会重建用户账户、资料、配置及登录会话表。
CREATE DATABASE IF NOT EXISTS `chat` DEFAULT CHARACTER SET utf8mb4;
USE `chat`;

DROP TABLE IF EXISTS `user_account`;
CREATE TABLE `user_account` (
  `uid` bigint unsigned NOT NULL AUTO_INCREMENT COMMENT '用户ID，MySQL自增，从100000开始',
  `account_id` varchar(32) DEFAULT NULL COMMENT '账户ID，用户设置；NULL:未设置，有效账户中唯一',
  `password_hash` varchar(255) NOT NULL DEFAULT '' COMMENT '32位小写MD5，不保存明文；空字符串表示未设置密码',
  `device_id` varchar(40) NOT NULL DEFAULT '' COMMENT '注册设备ID',
  `user_status` tinyint(2) unsigned NOT NULL DEFAULT '0' COMMENT '用户状态',
  `email` varchar(64) NOT NULL DEFAULT '' COMMENT 'Email',
  `country_code` varchar(4) NOT NULL DEFAULT '' COMMENT '手机号国家码，含+前缀，如+86、+81',
  `phone` varchar(32) DEFAULT NULL COMMENT '规范化手机号；NULL:未绑定，同一国家码下唯一，注销不自动释放',
  `reg_platform` tinyint(2) unsigned NOT NULL DEFAULT '0' COMMENT '注册平台',
  `created_ts` bigint NOT NULL DEFAULT '0',
  `updated_ts` bigint NOT NULL DEFAULT '0',
  `deleted_ts` bigint NOT NULL DEFAULT '0',
  `active_flag` tinyint unsigned GENERATED ALWAYS AS (IF(`deleted_ts`=0,1,NULL)) STORED COMMENT '有效账户唯一标记；注销后为NULL，释放账户ID',
  PRIMARY KEY (`uid`),
  UNIQUE KEY `uniq_account_id` (`account_id`,`active_flag`),
  UNIQUE KEY `uniq_phone` (`country_code`,`phone`)
) ENGINE=InnoDB AUTO_INCREMENT=100000 DEFAULT CHARSET=utf8mb4 COMMENT='用户表';

DROP TABLE IF EXISTS `user_profile`;
CREATE TABLE `user_profile` (
  `uid` bigint unsigned NOT NULL COMMENT '用户ID，关联user_account.uid，一对一',
  `nickname` varchar(64) NOT NULL DEFAULT '' COMMENT '昵称',
  `bio` varchar(255) NOT NULL DEFAULT '' COMMENT '个性签名',
  `first_name` varchar(32) NOT NULL DEFAULT '' COMMENT '名',
  `last_name` varchar(32) NOT NULL DEFAULT '' COMMENT '姓',
  `gender` tinyint(2) unsigned NOT NULL DEFAULT '0' COMMENT '性别',
  `birth_date` date DEFAULT NULL COMMENT '出生日期（YYYY-MM-DD），NULL表示未填写',
  `city_id` int NOT NULL DEFAULT '0' COMMENT '城市ID',
  `timezone` varchar(64) NOT NULL DEFAULT '' COMMENT '时区',
  `avatar_small` varchar(160) NOT NULL DEFAULT '' COMMENT '头像小图 72*72',
  `avatar_medium` varchar(160) NOT NULL DEFAULT '' COMMENT '头像中图 240*240',
  `avatar_large` varchar(160) NOT NULL DEFAULT '' COMMENT '头像大图 640*640',
  `created_ts` bigint NOT NULL DEFAULT '0',
  `updated_ts` bigint NOT NULL DEFAULT '0',
  `deleted_ts` bigint NOT NULL DEFAULT '0',
  PRIMARY KEY (`uid`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COMMENT='用户资料表';

-- 一对一配置及设备会话恢复时更新原记录，不通过deleted_ts释放业务唯一键。
-- RefreshToken轮换以旧refresh_token_hash和token_ver做CAS；AccessToken携带session_id及token_ver，鉴权检查撤销及过期。
-- 验证码使用带过期时间和尝试次数限制的缓存，不在关系表保存验证码明文。

DROP TABLE IF EXISTS `user_config`;
CREATE TABLE `user_config` (
  `config_id` bigint unsigned NOT NULL COMMENT '用户配置ID，雪花ID',
  `uid` bigint unsigned NOT NULL COMMENT '所属用户UID',
  `friend_policy` tinyint unsigned NOT NULL DEFAULT '1' COMMENT '好友申请策略；0:允许直接添加 1:需要验证 2:禁止添加',
  `allow_phone_search` tinyint unsigned NOT NULL DEFAULT '1' COMMENT '是否允许通过手机号搜索；0:否 1:是',
  `allow_account_id_search` tinyint unsigned NOT NULL DEFAULT '1' COMMENT '是否允许通过账户ID搜索；0:否 1:是',
  `notify_enabled` tinyint unsigned NOT NULL DEFAULT '1' COMMENT '是否开启消息通知；0:否 1:是',
  `notify_preview` tinyint unsigned NOT NULL DEFAULT '1' COMMENT '通知是否展示消息内容；0:否 1:是',
  `created_ts` bigint unsigned NOT NULL DEFAULT '0' COMMENT '创建时间，毫秒',
  `updated_ts` bigint unsigned NOT NULL DEFAULT '0' COMMENT '更新时间，毫秒',
  `deleted_ts` bigint unsigned NOT NULL DEFAULT '0' COMMENT '删除时间，毫秒；0:未删除',
  PRIMARY KEY (`config_id`),
  UNIQUE KEY `uniq_uid` (`uid`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COMMENT='用户隐私及通知配置，一人一条';

DROP TABLE IF EXISTS `user_session`;
CREATE TABLE `user_session` (
  `session_id` bigint unsigned NOT NULL COMMENT '登录会话ID，雪花ID',
  `uid` bigint unsigned NOT NULL COMMENT '所属用户UID',
  `device_id` varchar(64) CHARACTER SET ascii COLLATE ascii_bin NOT NULL COMMENT '设备ID，区分大小写',
  `platform` tinyint unsigned NOT NULL COMMENT '登录平台，枚举与用户服务保持一致',
  `device_name` varchar(128) NOT NULL DEFAULT '' COMMENT '设备名称',
  `app_ver` varchar(32) NOT NULL DEFAULT '' COMMENT '客户端版本',
  `refresh_token_hash` char(64) CHARACTER SET ascii COLLATE ascii_bin DEFAULT NULL COMMENT 'RefreshToken的SHA-256摘要；登出/移除设备时清空，不保存明文令牌',
  `token_ver` bigint unsigned NOT NULL DEFAULT '1' COMMENT '令牌版本；重新登录、登出、移除设备及改密时递增',
  `expires_ts` bigint unsigned NOT NULL DEFAULT '0' COMMENT '刷新令牌到期时间，毫秒；0:无有效令牌',
  `revoked_ts` bigint unsigned NOT NULL DEFAULT '0' COMMENT '撤销时间，毫秒；0:未撤销',
  `login_ip` varchar(45) NOT NULL DEFAULT '' COMMENT '最近登录IP，支持IPv4和IPv6',
  `login_ts` bigint unsigned NOT NULL DEFAULT '0' COMMENT '最近登录时间，毫秒',
  `active_ts` bigint unsigned NOT NULL DEFAULT '0' COMMENT '最近活跃时间，毫秒',
  `created_ts` bigint unsigned NOT NULL DEFAULT '0' COMMENT '首次创建时间，毫秒',
  `updated_ts` bigint unsigned NOT NULL DEFAULT '0' COMMENT '更新时间，毫秒',
  `deleted_ts` bigint unsigned NOT NULL DEFAULT '0' COMMENT '设备移除时间，毫秒；0:未移除',
  PRIMARY KEY (`session_id`),
  UNIQUE KEY `uniq_uid_device` (`uid`,`platform`,`device_id`),
  UNIQUE KEY `uniq_refresh_token_hash` (`refresh_token_hash`),
  KEY `idx_uid_sessions` (`uid`,`deleted_ts`,`revoked_ts`,`active_ts`,`session_id`),
  KEY `idx_expires` (`expires_ts`,`session_id`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COMMENT='用户登录设备及令牌会话，每用户每平台每设备一条';
