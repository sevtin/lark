-- 仅在空的 chat/message 开发库、服务停止时执行；不要导入存量库。
-- 100001 个用户，+86 13000000001..13000100001，密码统一为 12345678。
-- 第一个用户与其余用户互为好友，并建立完整的私聊关系；不伪造登录令牌和消息。
-- UID 与会话 ID 按自增起点预置连续值；其余主键使用预留 node=1023 的雪花 ID。
USE chat;
SET @seed_now = CAST(UNIX_TIMESTAMP(CURRENT_TIMESTAMP(3)) * 1000 AS UNSIGNED);
SET @seed_account_digits = 5;
SET @seed_base = ((@seed_now - 120000 - 1288834974657) << 22) | (1023 << 12);
SET @first_uid = 100000;

CREATE TEMPORARY TABLE seed_user (n int PRIMARY KEY, uid bigint unsigned NOT NULL, conv_id bigint unsigned, snow_id bigint unsigned NOT NULL);
INSERT INTO seed_user
WITH seed_digit AS (
  SELECT 0 AS n UNION ALL SELECT 1 UNION ALL SELECT 2 UNION ALL SELECT 3
  UNION ALL SELECT 4 UNION ALL SELECT 5 UNION ALL SELECT 6 UNION ALL SELECT 7
  UNION ALL SELECT 8 UNION ALL SELECT 9
)
SELECT n, 99999+n, IF(n>1,99998+n,NULL), @seed_base+n*4194304 FROM (
  SELECT 1+a.n+10*b.n+100*c.n+1000*d.n+10000*e.n AS n
  FROM seed_digit a CROSS JOIN seed_digit b CROSS JOIN seed_digit c
  CROSS JOIN seed_digit d CROSS JOIN seed_digit e
) numbers WHERE n <= 100000
UNION ALL SELECT 100001, 200000, 199999, @seed_base+100001*4194304;

START TRANSACTION;
INSERT INTO user_account
  (uid,account_id,password_hash,device_id,country_code,phone,reg_platform,created_ts,updated_ts)
SELECT uid,CONCAT('dev',LPAD(n,GREATEST(@seed_account_digits,CHAR_LENGTH(CAST(n AS CHAR))),'0')),MD5('12345678'),'dev-seed','+86',
  CAST(13000000000+n AS CHAR),1,@seed_now,@seed_now FROM seed_user;
INSERT INTO user_profile (uid,nickname,timezone,created_ts,updated_ts)
SELECT uid,CONCAT('开发用户',LPAD(n,GREATEST(@seed_account_digits,CHAR_LENGTH(CAST(n AS CHAR))),'0')),'Asia/Shanghai',@seed_now,@seed_now FROM seed_user;
INSERT INTO user_config (config_id,uid,created_ts,updated_ts)
SELECT snow_id+1,uid,@seed_now,@seed_now FROM seed_user;

INSERT INTO friend_request
  (request_id,sender_uid,receiver_uid,request_msg,source,status,handler_uid,handled_ts,created_ts,updated_ts)
SELECT snow_id+2,@first_uid,uid,'开发环境好友数据',1,1,uid,@seed_now,@seed_now,@seed_now
FROM seed_user WHERE n>1;
INSERT INTO conversation
  (conv_id,creator_uid,conv_type,private_uid_low,private_uid_high,member_count,member_ver,created_ts,updated_ts)
SELECT conv_id,@first_uid,1,@first_uid,uid,2,1,@seed_now,@seed_now FROM seed_user WHERE n>1;
INSERT INTO friend (relation_id,uid,friend_uid,conv_id,source,ver,created_ts,updated_ts)
SELECT snow_id+4,@first_uid,uid,conv_id,1,n-1,@seed_now,@seed_now FROM seed_user WHERE n>1;
INSERT INTO friend (relation_id,uid,friend_uid,conv_id,source,ver,created_ts,updated_ts)
SELECT snow_id+5,uid,@first_uid,conv_id,1,1,@seed_now,@seed_now FROM seed_user WHERE n>1;
INSERT INTO user_list_state (state_id,uid,list_type,ver,created_ts,updated_ts)
SELECT snow_id+6,uid,1,IF(n=1,100000,1),@seed_now,@seed_now FROM seed_user;
INSERT INTO user_list_state (state_id,uid,list_type,created_ts,updated_ts)
SELECT snow_id+7,uid,2,@seed_now,@seed_now FROM seed_user;
INSERT INTO conversation_member (conv_id,member_uid,member_ver,joined_ts,created_ts,updated_ts)
SELECT conv_id,@first_uid,1,@seed_now,@seed_now,@seed_now FROM seed_user WHERE n>1;
INSERT INTO conversation_member (conv_id,member_uid,member_ver,joined_ts,created_ts,updated_ts)
SELECT conv_id,uid,1,@seed_now,@seed_now,@seed_now FROM seed_user WHERE n>1;
INSERT INTO user_conversation (uid,conv_id,conv_type,state_ver,created_ts,updated_ts)
SELECT @first_uid,conv_id,1,1,@seed_now,@seed_now FROM seed_user WHERE n>1;
INSERT INTO user_conversation (uid,conv_id,conv_type,state_ver,created_ts,updated_ts)
SELECT uid,conv_id,1,1,@seed_now,@seed_now FROM seed_user WHERE n>1;
COMMIT;

DROP TEMPORARY TABLE seed_user;
