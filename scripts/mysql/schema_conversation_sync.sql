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
