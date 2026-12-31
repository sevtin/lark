-- 设计约定：业务数据正确性由程序校验和事务保证；不使用、不得新增 CONSTRAINT ... CHECK 约束。
-- 主键、唯一索引、NOT NULL和既有外键继续保留；枚举、范围、状态关联及SEQ边界由写入程序负责。
-- 仅用于明确要求清空全部IM数据的开发/测试初始化，会删除 chat、message 及旧版三个业务库的所有表。
-- 从仓库根目录执行：mysql < scripts/mysql/reset_all.sql
-- 先停止所有服务；执行后由协调初始化程序重置Redis、生成共同epoch并初始化发号器。
-- 未完成epoch/Redis协调前禁止对外提供服务；不要用本文件升级已有数据。
DROP DATABASE IF EXISTS message;
DROP DATABASE IF EXISTS chat;
-- 清除旧版本开发库。
DROP DATABASE IF EXISTS im_message;
DROP DATABASE IF EXISTS im_conversation;
DROP DATABASE IF EXISTS im_user;
SOURCE scripts/mysql/schema_user.sql;
SOURCE scripts/mysql/schema_conversation.sql;
SOURCE scripts/mysql/schema_friend.sql;
SOURCE scripts/mysql/schema_group.sql;
SOURCE scripts/mysql/schema_user_list.sql;
SOURCE scripts/mysql/schema_message.sql;
SOURCE scripts/mysql/schema_message_relation.sql;
SOURCE scripts/mysql/schema_wallet.sql;
SOURCE scripts/mysql/schema_scheduler.sql;
