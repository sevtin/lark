-- 部署前停止 friend 写入器，备份受影响的 friend 和 user_list_state。
-- 为已有黑名单好友发布一次通讯录增量；保留有效好友关系、备注及历史。
-- 重复执行仅再次推进受影响用户的列表版本，不新增或删除业务关系。
USE `chat`;
START TRANSACTION;
SET @blocked_contact_now_ms = CAST(UNIX_TIMESTAMP(CURRENT_TIMESTAMP(3)) * 1000 AS UNSIGNED);

UPDATE user_list_state s
SET s.ver=s.ver+1, s.updated_ts=@blocked_contact_now_ms
WHERE s.list_type=1 AND EXISTS (
  SELECT 1 FROM friend f
  JOIN user_block b ON b.uid=f.uid AND b.blocked_uid=f.friend_uid AND b.deleted_ts=0
  WHERE f.uid=s.uid AND f.deleted_ts=0
);

UPDATE friend f
JOIN user_block b ON b.uid=f.uid AND b.blocked_uid=f.friend_uid AND b.deleted_ts=0
JOIN user_list_state s ON s.uid=f.uid AND s.list_type=1
SET f.ver=s.ver, f.updated_ts=@blocked_contact_now_ms
WHERE f.deleted_ts=0;
COMMIT;
