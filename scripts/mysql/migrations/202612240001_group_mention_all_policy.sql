-- 已有 chat 库为群聊 @所有人增加普通成员权限开关，默认仅群主和管理员。
USE `chat`;

ALTER TABLE `group_config`
  ADD COLUMN `mention_all_policy` tinyint unsigned NOT NULL DEFAULT '0'
    COMMENT '@所有人权限；0:仅群主和管理员 1:全部有效成员'
    AFTER `invite_policy`;
