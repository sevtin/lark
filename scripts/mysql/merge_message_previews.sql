-- 在独立 mysql 会话中停写、备份后执行。每张表的三列由一次 InnoDB ALTER 添加。
USE message;
DROP PROCEDURE IF EXISTS migrate_message_previews;
DELIMITER //
CREATE PROCEDURE migrate_message_previews()
SQL SECURITY INVOKER
migration: BEGIN
  DECLARE head_columns, personal_columns, incompatible_columns INT;
  DECLARE missing_heads, mismatched_previews BIGINT UNSIGNED;
  DECLARE EXIT HANDLER FOR SQLEXCEPTION
  BEGIN
    ROLLBACK;
    RESIGNAL;
  END;

  SELECT COUNT(CASE WHEN table_name='message_commit_head' THEN 1 END),
         COUNT(CASE WHEN table_name='message_read_state' THEN 1 END),
         COUNT(CASE WHEN column_type<>'bigint unsigned' OR is_nullable<>'NO'
                      OR NOT (column_default <=> '0') OR generation_expression<>'' THEN 1 END)
  INTO head_columns, personal_columns, incompatible_columns
  FROM information_schema.columns
  WHERE table_schema=DATABASE() AND table_name IN ('message_commit_head','message_read_state')
    AND column_name IN ('preview_msg_seq','preview_visible_from_seq','preview_srv_ts');

  IF incompatible_columns<>0 OR head_columns NOT IN (0,3) OR personal_columns NOT IN (0,3) THEN
    SIGNAL SQLSTATE '45000' SET MESSAGE_TEXT='Unexpected preview column definitions; inspect both state tables';
  END IF;
  IF NOT EXISTS (SELECT 1 FROM information_schema.tables
                 WHERE table_schema=DATABASE() AND table_name='message_summary_head') THEN
    IF head_columns=3 AND personal_columns=3 THEN
      SELECT 'no legacy table; no changes' AS migration_status;
      LEAVE migration;
    END IF;
    SIGNAL SQLSTATE '45000' SET MESSAGE_TEXT='Missing message_summary_head; restore source before migration';
  END IF;

  -- 先核对源数据，再执行会隐式提交的 DDL。
  SELECT COUNT(CASE WHEN h.conv_id IS NULL THEN 1 END),
         COUNT(CASE WHEN s.msg_seq=0 OR s.msg_seq>h.msg_seq
                      OR s.visible_from_seq=0 OR s.visible_from_seq>s.msg_seq THEN 1 END)
  INTO missing_heads, mismatched_previews
  FROM message_summary_head s LEFT JOIN message_commit_head h ON h.conv_id=s.conv_id;
  IF missing_heads<>0 OR mismatched_previews<>0 THEN
    SIGNAL SQLSTATE '45000' SET MESSAGE_TEXT='Missing commit head or invalid preview sequence or origin';
  END IF;

  IF head_columns=0 THEN
    ALTER TABLE message_commit_head
      ADD COLUMN preview_msg_seq bigint unsigned NOT NULL DEFAULT 0 COMMENT '公共预览消息SEQ，0表示无摘要',
      ADD COLUMN preview_visible_from_seq bigint unsigned NOT NULL DEFAULT 0 COMMENT '公共预览原始可见位置，撤回时保持不变',
      ADD COLUMN preview_srv_ts bigint unsigned NOT NULL DEFAULT 0 COMMENT '公共预览服务端时间（Unix毫秒）';
  END IF;
  IF personal_columns=0 THEN
    ALTER TABLE message_read_state
      ADD COLUMN preview_msg_seq bigint unsigned NOT NULL DEFAULT 0 COMMENT '个人定向预览消息SEQ，0表示无摘要',
      ADD COLUMN preview_visible_from_seq bigint unsigned NOT NULL DEFAULT 0 COMMENT '个人定向预览原始可见位置，撤回时保持不变',
      ADD COLUMN preview_srv_ts bigint unsigned NOT NULL DEFAULT 0 COMMENT '个人定向预览服务端时间（Unix毫秒）';
  END IF;

  START TRANSACTION;
  -- 两表一起回填并提交。任何已有摘要都意味着不能再从旧表覆盖，只做核对。
  IF NOT EXISTS (SELECT 1 FROM message_commit_head
                 WHERE preview_msg_seq<>0 OR preview_visible_from_seq<>0 OR preview_srv_ts<>0)
     AND NOT EXISTS (SELECT 1 FROM message_read_state
                     WHERE preview_msg_seq<>0 OR preview_visible_from_seq<>0 OR preview_srv_ts<>0) THEN
    UPDATE message_commit_head h JOIN message_summary_head s
     ON s.conv_id=h.conv_id AND s.audience_uid=0
    SET h.preview_msg_seq=s.msg_seq,h.preview_visible_from_seq=s.visible_from_seq,h.preview_srv_ts=s.srv_ts;

    INSERT INTO message_read_state (conv_id,uid,preview_msg_seq,preview_visible_from_seq,preview_srv_ts)
    SELECT s.conv_id,s.audience_uid,s.msg_seq,s.visible_from_seq,s.srv_ts
    FROM message_summary_head s WHERE s.audience_uid>0
    ON DUPLICATE KEY UPDATE preview_msg_seq=s.msg_seq,
     preview_visible_from_seq=s.visible_from_seq,preview_srv_ts=s.srv_ts;
  END IF;

  SELECT COUNT(*) INTO mismatched_previews
    FROM message_summary_head s
    LEFT JOIN message_commit_head h ON h.conv_id=s.conv_id
    LEFT JOIN message_read_state r ON r.conv_id=s.conv_id AND r.uid=s.audience_uid
    WHERE h.conv_id IS NULL
       OR (s.audience_uid=0 AND (h.preview_msg_seq<>s.msg_seq
           OR h.preview_visible_from_seq<>s.visible_from_seq OR h.preview_srv_ts<>s.srv_ts))
       OR (s.audience_uid>0 AND (r.uid IS NULL OR r.preview_msg_seq<>s.msg_seq
           OR r.preview_visible_from_seq<>s.visible_from_seq OR r.preview_srv_ts<>s.srv_ts));
  -- 反向核对两类摘要，允许只有提交水位或个人已读状态的全零行。
  IF mismatched_previews<>0 OR EXISTS (
    SELECT 1 FROM message_commit_head h
    WHERE (h.preview_msg_seq<>0 OR h.preview_visible_from_seq<>0 OR h.preview_srv_ts<>0)
      AND NOT EXISTS (
        SELECT 1 FROM message_summary_head s
        WHERE s.conv_id=h.conv_id AND s.audience_uid=0
      )
  ) OR EXISTS (
    SELECT 1 FROM message_read_state r
    WHERE (r.preview_msg_seq<>0 OR r.preview_visible_from_seq<>0 OR r.preview_srv_ts<>0)
      AND NOT EXISTS (
        SELECT 1 FROM message_summary_head s
        WHERE s.conv_id=r.conv_id AND s.audience_uid=r.uid AND s.audience_uid>0
      )
  ) THEN
    SIGNAL SQLSTATE '45000' SET MESSAGE_TEXT='Preview mismatch; migration stopped without overwriting existing state';
  END IF;
  COMMIT;
  SELECT missing_heads AS missing_heads;
  SELECT mismatched_previews AS mismatched_previews;
END//
DELIMITER ;
CALL migrate_message_previews();
DROP PROCEDURE migrate_message_previews;
