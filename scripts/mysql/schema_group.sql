-- 设计约定：业务数据正确性由程序校验和事务保证；不使用、不得新增 CONSTRAINT ... CHECK 约束。
-- 主键、唯一索引、NOT NULL和既有外键继续保留；枚举、范围、状态关联及SEQ边界由写入程序负责。
-- MySQL 8.0：群沿用conversation（conv_type=2）和conversation_member，不重复建群及成员表。
-- 群主/管理员沿用role；全员禁言沿用permissions，个人禁言沿用banned_rights及banned_until_ts。
-- permissions/banned_rights：bit0禁发文字 bit1禁发媒体 bit2禁邀请 bit3禁改资料 bit4禁置顶；禁言同时设置bit0和bit1。
-- 普通成员有效限制为permissions与未过期banned_rights的按位或；群主/管理员按既有角色及admin_rights规则鉴权。
-- group_config、group_notice与conversation一对一；恢复时更新原记录。
-- 申请审批以status=0做CAS，检查群状态、审批权限及成员数；过期申请先置status=4再重新申请。
-- 加人/移除/转让群主须锁定conversation行，在同一事务维护成员、个人会话、member_count及member_ver。
-- 群主角色只在conversation_member.role维护；不另存owner_uid。解散群关闭conversation，保留历史关系。
-- 用户群列表同步见schema_user_list.sql；直接维护user_conversation群列表投影；隐藏会话不产生退群墓碑。
USE `chat`;

CREATE TABLE IF NOT EXISTS `group_config` (
  `config_id` bigint unsigned NOT NULL COMMENT '群配置ID，雪花ID',
  `conv_id` bigint unsigned NOT NULL COMMENT '群会话ID，关联conversation.conv_id',
  `join_policy` tinyint unsigned NOT NULL DEFAULT '1' COMMENT '入群策略；0:允许直接加入 1:需要审批 2:仅限邀请',
  `invite_policy` tinyint unsigned NOT NULL DEFAULT '0' COMMENT '邀请权限；0:群主和管理员 1:所有成员；仍须检查permissions',
  `mention_all_policy` tinyint unsigned NOT NULL DEFAULT '0' COMMENT '@所有人权限；0:仅群主和管理员 1:全部有效成员',
  `search_enabled` tinyint unsigned NOT NULL DEFAULT '1' COMMENT '是否允许按群名称/会话ID搜索；0:否 1:是；新建群默认允许',
  `history_visible` tinyint unsigned NOT NULL DEFAULT '0' COMMENT '新成员是否可见入群前历史；0:否 1:是；加入时写入成员min_visible_seq',
  `member_limit` int unsigned NOT NULL DEFAULT '300000' COMMENT '有效成员数上限，默认支持三十万人群；创建/加人事务中校验',
  `created_ts` bigint unsigned NOT NULL DEFAULT '0' COMMENT '创建时间，毫秒',
  `updated_ts` bigint unsigned NOT NULL DEFAULT '0' COMMENT '更新时间，毫秒',
  `deleted_ts` bigint unsigned NOT NULL DEFAULT '0' COMMENT '删除时间，毫秒；0:未删除',
  PRIMARY KEY (`config_id`),
  UNIQUE KEY `uniq_conv` (`conv_id`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COMMENT='群入群策略及功能配置';

CREATE TABLE IF NOT EXISTS `group_notice` (
  `notice_id` bigint unsigned NOT NULL COMMENT '群公告ID，雪花ID',
  `conv_id` bigint unsigned NOT NULL COMMENT '群会话ID',
  `content` text NOT NULL COMMENT '当前公告正文；空字符串表示清空公告',
  `publisher_uid` bigint unsigned NOT NULL COMMENT '最近发布/编辑公告的用户UID',
  `ver` bigint unsigned NOT NULL DEFAULT '1' COMMENT '公告版本，每次更新递增，按期望版本CAS更新',
  `created_ts` bigint unsigned NOT NULL DEFAULT '0' COMMENT '首次创建时间，毫秒',
  `updated_ts` bigint unsigned NOT NULL DEFAULT '0' COMMENT '更新时间，毫秒',
  `deleted_ts` bigint unsigned NOT NULL DEFAULT '0' COMMENT '删除时间，毫秒；0:未删除',
  PRIMARY KEY (`notice_id`),
  UNIQUE KEY `uniq_conv` (`conv_id`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COMMENT='群当前公告，每群一条，不作为公告历史';

CREATE TABLE IF NOT EXISTS `group_request` (
  `request_id` bigint unsigned NOT NULL COMMENT '入群申请ID，雪花ID',
  `conv_id` bigint unsigned NOT NULL COMMENT '目标群会话ID',
  `applicant_uid` bigint unsigned NOT NULL COMMENT '申请人UID',
  `request_msg` varchar(255) NOT NULL DEFAULT '' COMMENT '申请说明',
  `status` tinyint unsigned NOT NULL DEFAULT '0' COMMENT '0:待处理 1:已同意 2:已拒绝 3:已撤销 4:已过期',
  `handler_uid` bigint unsigned NOT NULL DEFAULT '0' COMMENT '审批人UID；0:未处理或系统处理',
  `handle_msg` varchar(255) NOT NULL DEFAULT '' COMMENT '处理说明',
  `handled_ts` bigint unsigned NOT NULL DEFAULT '0' COMMENT '处理时间，毫秒；0:未处理',
  `expires_ts` bigint unsigned NOT NULL DEFAULT '0' COMMENT '申请到期时间，毫秒；0:不过期',
  `created_ts` bigint unsigned NOT NULL DEFAULT '0' COMMENT '申请时间，毫秒',
  `updated_ts` bigint unsigned NOT NULL DEFAULT '0' COMMENT '更新时间，毫秒',
  `deleted_ts` bigint unsigned NOT NULL DEFAULT '0' COMMENT '全局删除时间，毫秒；0:未删除，不用于单方隐藏申请',
  `pending_flag` tinyint unsigned GENERATED ALWAYS AS (IF(`status`=0 AND `deleted_ts`=0,1,NULL)) STORED COMMENT '待处理唯一标记；已处理为NULL，保留历史',
  PRIMARY KEY (`request_id`),
  UNIQUE KEY `uniq_pending_member` (`conv_id`,`applicant_uid`,`pending_flag`),
  KEY `idx_group_requests` (`conv_id`,`deleted_ts`,`status`,`created_ts`,`request_id`),
  KEY `idx_user_requests` (`applicant_uid`,`deleted_ts`,`status`,`created_ts`,`request_id`),
  KEY `idx_expiring_requests` (`status`,`expires_ts`,`request_id`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COMMENT='入群申请及审批记录，每群每人只允许一条待处理申请';

USE chat;
CREATE TABLE IF NOT EXISTS group_member_batch (
 batch_id bigint unsigned NOT NULL COMMENT '建群成员批次ID，雪花ID',
 conv_id bigint unsigned NOT NULL COMMENT '目标群ID',
 operator_uid bigint unsigned NOT NULL COMMENT '受理邀请的操作者UID',
 operation tinyint unsigned NOT NULL DEFAULT 0 COMMENT '0建群初始邀请 1追加邀请',
 base_member_ver bigint unsigned NOT NULL DEFAULT 1 COMMENT '受理时成员版本，较新的退出或移除优先',
 task_id bigint unsigned NOT NULL DEFAULT 0 COMMENT '同一请求的任务ID；旧任务为0',
 member_uids json NOT NULL COMMENT '本批受邀UID数组，最多500个',
 failed_member_uids json NULL COMMENT '已完成批次中跳过的UID；NULL:无人跳过',
 member_count int unsigned NOT NULL COMMENT '本批请求人数',
 status tinyint unsigned NOT NULL DEFAULT 0 COMMENT '0待处理 1已完成（可含部分跳过） 2整批失败',
 published_ts bigint unsigned NOT NULL DEFAULT 0 COMMENT 'MQ投递确认时间，0待发布',
 available_ts bigint unsigned NOT NULL DEFAULT 0 COMMENT '下次允许发布的时间，含发布租约',
 created_ts bigint unsigned NOT NULL COMMENT '创建时间，Unix毫秒',
 completed_ts bigint unsigned NOT NULL DEFAULT 0 COMMENT '处理完成时间，Unix毫秒',
 PRIMARY KEY (batch_id),
 KEY idx_dispatch(status,published_ts,available_ts,batch_id),
 KEY idx_group(conv_id,batch_id),
 KEY idx_task(conv_id,task_id,batch_id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COMMENT='建群成员批次及事务outbox，成功或失败均幂等记录';
