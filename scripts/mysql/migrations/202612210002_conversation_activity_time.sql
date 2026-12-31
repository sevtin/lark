-- 已有 chat 库在部署时间游标查询前执行一次。
USE `chat`;

ALTER TABLE `conversation_public_activity`
  ADD KEY `idx_activity_time` (`preview_srv_ts`,`conv_id`);

ALTER TABLE `conversation_personal_activity`
  ADD KEY `idx_activity_time` (`uid`,`preview_srv_ts`,`conv_id`);
