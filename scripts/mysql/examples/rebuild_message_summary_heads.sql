-- 停止消息写入后执行。按原消息位置选预览，撤回提示保留自己的 SEQ 和时间。
-- 当前协议 MSG_TYPE_OPERATION_TIP=11。个人删除、入群及清空边界仍由读取方判断。
USE message;
DROP PROCEDURE IF EXISTS rebuild_message_previews;
DELIMITER //
CREATE PROCEDURE rebuild_message_previews()
SQL SECURITY INVOKER
BEGIN
  DECLARE EXIT HANDLER FOR SQLEXCEPTION
  BEGIN
    ROLLBACK;
    DROP TEMPORARY TABLE IF EXISTS rebuilt_previews;
    RESIGNAL;
  END;

  CREATE TEMPORARY TABLE rebuilt_previews (
   conv_id BIGINT UNSIGNED NOT NULL,
   audience_uid BIGINT UNSIGNED NOT NULL,
   msg_seq BIGINT UNSIGNED NOT NULL,
   origin BIGINT UNSIGNED NOT NULL,
   srv_ts BIGINT UNSIGNED NOT NULL,
   PRIMARY KEY(conv_id,audience_uid)
  );
  START TRANSACTION;
  -- 在排序前检查全部有效消息，不能让越界记录被较新的合法摘要掩盖。
  IF EXISTS (
   SELECT 1 FROM message m LEFT JOIN message_commit_head h ON h.conv_id=m.conv_id
   WHERE m.status=0 AND m.deleted_ts=0 AND (
     h.conv_id IS NULL OR m.msg_seq=0 OR m.msg_seq>h.msg_seq
     OR (m.msg_type=11 AND m.ref_seq>0 AND m.ref_seq>=m.msg_seq)
   )
  ) THEN
   SIGNAL SQLSTATE '45000' SET MESSAGE_TEXT='Missing commit head or invalid message sequence or recall origin';
  END IF;

  INSERT INTO rebuilt_previews (conv_id,audience_uid,msg_seq,origin,srv_ts)
  WITH candidates AS (
   SELECT m.conv_id,IF(m.conv_type=1 OR m.visibility_scope=0,0,r.uid) AS audience_uid,
          m.msg_seq,IF(m.msg_type=11 AND m.ref_seq>0,m.ref_seq,m.msg_seq) AS origin,m.srv_ts
   FROM message m
   LEFT JOIN message_user_rule r ON m.conv_type<>1 AND m.visibility_scope=1
     AND r.conv_id=m.conv_id AND r.msg_seq=m.msg_seq
   WHERE m.status=0 AND m.deleted_ts=0
     AND (m.conv_type=1 OR m.visibility_scope=0 OR r.uid>0)
  ), ranked AS (
   SELECT conv_id,audience_uid,msg_seq,origin,srv_ts,
          ROW_NUMBER() OVER (PARTITION BY conv_id,audience_uid ORDER BY origin DESC,msg_seq DESC) AS pos
   FROM candidates
  )
  SELECT conv_id,audience_uid,msg_seq,origin,srv_ts FROM ranked WHERE pos=1;

  UPDATE message_commit_head h LEFT JOIN rebuilt_previews p
   ON p.conv_id=h.conv_id AND p.audience_uid=0
  SET h.preview_msg_seq=IFNULL(p.msg_seq,0),h.preview_visible_from_seq=IFNULL(p.origin,0),
   h.preview_srv_ts=IFNULL(p.srv_ts,0);

  UPDATE message_read_state SET preview_msg_seq=0,preview_visible_from_seq=0,preview_srv_ts=0
  WHERE preview_msg_seq<>0 OR preview_visible_from_seq<>0 OR preview_srv_ts<>0;
  INSERT INTO message_read_state (conv_id,uid,preview_msg_seq,preview_visible_from_seq,preview_srv_ts)
  SELECT p.conv_id,p.audience_uid,p.msg_seq,p.origin,p.srv_ts
  FROM rebuilt_previews p WHERE p.audience_uid>0
  ON DUPLICATE KEY UPDATE preview_msg_seq=p.msg_seq,
   preview_visible_from_seq=p.origin,preview_srv_ts=p.srv_ts;
  COMMIT;
  DROP TEMPORARY TABLE rebuilt_previews;
END//
DELIMITER ;
CALL rebuild_message_previews();
DROP PROCEDURE rebuild_message_previews;
