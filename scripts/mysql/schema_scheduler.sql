-- MySQL 8.0：调度任务执行记录，数据库由 configs/scheduler.yaml 的 mysql.db 指定。
-- 只创建缺失表，不升级已有结构；已有库须按实际结构单独编写增量迁移。
-- 每次实际执行保存一条记录，不按用户或任务接收人复制，不作为分布式任务锁。
-- 状态与终态转换由程序保证，不新增外键或CHECK约束，不自动迁移。
-- started_at/finished_at保留DATETIME；其余时间统一Unix毫秒，deleted_ts=0表示未删除。
CREATE TABLE IF NOT EXISTS `job_records` (
  `id` bigint unsigned NOT NULL AUTO_INCREMENT COMMENT '执行记录ID，MySQL自增',
  `cron_expr` varchar(64) NOT NULL DEFAULT '' COMMENT 'Cron表达式，含秒字段，由任务注册时校验',
  `job_name` varchar(60) NOT NULL DEFAULT '' COMMENT '任务名称',
  `args` varchar(255) NOT NULL DEFAULT '' COMMENT '命令行任务参数',
  `started_at` datetime DEFAULT NULL COMMENT '开始时间；NULL:未开始',
  `finished_at` datetime DEFAULT NULL COMMENT '结束时间；NULL:未结束',
  `exec_status` tinyint unsigned NOT NULL DEFAULT '0' COMMENT '0:未开始 1:运行中 2:成功 3:失败 4:停服取消',
  `result_msg` varchar(512) NOT NULL DEFAULT '' COMMENT '执行结果或错误摘要，最多512字符',
  `created_ts` bigint unsigned NOT NULL DEFAULT '0' COMMENT '创建时间，毫秒',
  `updated_ts` bigint unsigned NOT NULL DEFAULT '0' COMMENT '更新时间，毫秒',
  `deleted_ts` bigint unsigned NOT NULL DEFAULT '0' COMMENT '删除时间，毫秒；0:未删除',
  PRIMARY KEY (`id`),
  KEY `idx_name_started` (`job_name`,`started_at`),
  KEY `idx_status_started` (`exec_status`,`started_at`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COMMENT='定时任务执行记录，每次实际执行一条';
