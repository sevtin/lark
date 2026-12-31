-- 新建群默认允许被搜索，只调整列默认值，保留已有群的当前配置。
USE `chat`;

ALTER TABLE `group_config`
  ALTER COLUMN `search_enabled` SET DEFAULT '1';
