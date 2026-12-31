-- 切换前在 chat 库只读核对。单向删除好友允许私聊 removed_ts 非零，仍需检查历史边界。
SELECT u.uid, u.conv_id
FROM user_conversation AS u
LEFT JOIN conversation_member AS m
  ON m.conv_id = u.conv_id AND m.member_uid = u.uid
WHERE u.member_status = 0
  AND (m.conv_id IS NULL OR m.member_status <> u.member_status
       OR m.role <> u.role OR m.min_visible_seq <> u.min_visible_seq
       OR m.clear_seq <> u.clear_seq
       OR (u.conv_type IN (2, 3) AND u.removed_ts <> 0))
UNION ALL
-- 反向检查有效成员缺少个人行或个人状态失效。两段结果互斥。
SELECT m.member_uid AS uid, m.conv_id
FROM conversation_member AS m
LEFT JOIN user_conversation AS u
  ON u.uid = m.member_uid AND u.conv_id = m.conv_id
WHERE m.member_status = 0
  AND (u.uid IS NULL OR u.member_status <> 0);
