-- 仅在消息库执行。调用方先经 friend/group 核验成员资格，再传入可信会话类型与历史边界。
-- lower 为排他下界，取入群最小可见 SEQ 减一（最小为零）、全局清空、本人清空的最大值。
USE message;
SET @uid=2,@conv_id=1,@conv_type=2,@lower=0,@before_seq=NULL;
-- 可见历史示例。服务分页还限制扫描候选数，并按最后扫描位置续页。
SELECT m.conv_id,m.msg_seq,m.sender_uid,m.body,m.status,m.change_seq
FROM message m
WHERE m.conv_id=@conv_id AND m.deleted_ts=0 AND m.status=0 AND m.msg_seq>@lower
 AND (@before_seq IS NULL OR m.msg_seq<@before_seq)
 AND (m.msg_type<>11 OR (m.ref_seq>@lower AND m.ref_seq<m.msg_seq))
 AND (@conv_type=1 OR m.visibility_scope=0 OR (m.visibility_scope=1 AND EXISTS (
   SELECT 1 FROM message_user_rule r WHERE r.conv_id=m.conv_id AND r.msg_seq=m.msg_seq AND r.uid=@uid)))
 AND NOT EXISTS (SELECT 1 FROM message_user_delete d WHERE d.conv_id=m.conv_id AND d.uid=@uid
   AND (d.msg_seq=m.msg_seq OR (m.msg_type=11 AND d.msg_seq=m.ref_seq)))
ORDER BY m.msg_seq DESC LIMIT 50;

-- 普通未读使用有符号基线。仅当入群或清空边界超过已读位置且未覆盖末尾时，换算剩余可见数量。
SELECT CASE
 WHEN GREATEST(@lower,COALESCE(s.read_seq,0))>=h.msg_seq THEN 0
 WHEN @lower<=COALESCE(s.read_seq,0) THEN GREATEST(0,h.total_msg_count-COALESCE(s.msg_count,0))
 ELSE (SELECT COUNT(*) FROM message m
   LEFT JOIN message_user_rule r ON r.conv_id=m.conv_id AND r.msg_seq=m.msg_seq AND r.uid=@uid
   WHERE m.conv_id=h.conv_id AND m.msg_seq>@lower AND m.msg_seq<=h.msg_seq
     AND m.deleted_ts=0 AND m.status=0 AND m.sender_uid<>@uid
     AND (@conv_type=1 OR m.visibility_scope=0 OR (m.visibility_scope=1 AND r.uid IS NOT NULL))
     AND (m.unread_mode=1 OR (m.unread_mode=2 AND r.is_unread_target=1))
     AND NOT EXISTS (SELECT 1 FROM message_user_delete d
                     WHERE d.conv_id=m.conv_id AND d.msg_seq=m.msg_seq AND d.uid=@uid))
 END AS unread_count
FROM message_commit_head h
LEFT JOIN message_read_state s ON s.conv_id=h.conv_id AND s.uid=@uid
WHERE h.conv_id=@conv_id;
