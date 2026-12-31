-- 部署黑名单会话隐藏功能前停止 friend 写入器。
-- 将已有有效黑名单对应的操作者列表项隐藏，同事务登记同步变化；保留好友关系及消息历史。
USE `chat`;

CREATE TEMPORARY TABLE `blocked_conversation_visibility` (
  `uid` bigint unsigned NOT NULL,
  `conv_id` bigint unsigned NOT NULL,
  PRIMARY KEY (`uid`, `conv_id`)
) ENGINE=InnoDB;

START TRANSACTION;
SET @blocked_visibility_now_ms = CAST(UNIX_TIMESTAMP(CURRENT_TIMESTAMP(3)) * 1000 AS UNSIGNED);

INSERT INTO `blocked_conversation_visibility` (`uid`, `conv_id`)
SELECT u.uid, u.conv_id
FROM user_conversation u
JOIN conversation c ON c.conv_id=u.conv_id AND c.conv_type=1
JOIN user_block b ON b.uid=u.uid
  AND b.blocked_uid=IF(c.private_uid_low=u.uid,c.private_uid_high,c.private_uid_low)
  AND b.deleted_ts=0
WHERE u.member_status=0 AND u.removed_ts=0;

UPDATE user_conversation u
JOIN blocked_conversation_visibility b ON b.uid=u.uid AND b.conv_id=u.conv_id
SET u.removed_ts=@blocked_visibility_now_ms, u.updated_ts=@blocked_visibility_now_ms,
    u.state_ver=u.state_ver+1;

INSERT INTO conversation_sync_pending (`uid`, `conv_id`)
SELECT uid, conv_id FROM blocked_conversation_visibility
ON DUPLICATE KEY UPDATE uid=conversation_sync_pending.uid;

COMMIT;
DROP TEMPORARY TABLE `blocked_conversation_visibility`;
