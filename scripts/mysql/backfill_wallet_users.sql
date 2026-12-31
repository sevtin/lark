-- 显式维护SQL：仅为有效用户补齐CNY钱包及支付安全记录；不覆盖现有记录。
-- 先部署schema_wallet.sql。仅在单个维护会话中串行执行，不接入应用启动。
-- 已注销用户不开户；零余额开户不生成wallet_flow或wallet_outbox。
-- 钱包ID按项目雪花位布局生成；node=1022为此SQL维护会话预留，勿与在线实例重复。
USE `chat`;

SET @wallet_asset_currency = 1;
SET @wallet_currency = 'CNY';
SET @wallet_status_normal = 1;
SET @wallet_snowflake_epoch_ms = 1288834974657;
SET @wallet_snowflake_node = 1022;
SET @wallet_snowflake_node_shift = 12;
SET @wallet_snowflake_time_shift = 22;
SET @wallet_snowflake_sequence_capacity = 4096;
SET @wallet_snowflake_node_mask = 1023;

SET TRANSACTION ISOLATION LEVEL REPEATABLE READ;
START TRANSACTION;
SET @wallet_initialized_ts = CAST(UNIX_TIMESTAMP(CURRENT_TIMESTAMP(3)) * 1000 AS UNSIGNED);
-- 兼顾同一维护SQL重跑时已使用的毫秒范围，不复用既有钱包ID。
SELECT GREATEST(@wallet_initialized_ts, COALESCE(MAX(wallet_id >> @wallet_snowflake_time_shift) + @wallet_snowflake_epoch_ms + 1, 0))
  INTO @wallet_id_start_ms
  FROM wallet
 WHERE ((wallet_id >> @wallet_snowflake_node_shift) & @wallet_snowflake_node_mask) = @wallet_snowflake_node;

CREATE TEMPORARY TABLE wallet_backfill_candidates (
  uid bigint unsigned NOT NULL PRIMARY KEY,
  ordinal bigint unsigned NOT NULL
) ENGINE=InnoDB;

INSERT INTO wallet_backfill_candidates (uid, ordinal)
SELECT u.uid, ROW_NUMBER() OVER (ORDER BY u.uid)
  FROM user_account u
  LEFT JOIN wallet w ON w.uid = u.uid AND w.asset_type = @wallet_asset_currency AND w.currency = @wallet_currency
 WHERE u.deleted_ts = 0 AND w.wallet_id IS NULL;

INSERT INTO wallet (wallet_id, uid, asset_type, currency, balance, frozen_amount, status, ver, created_ts, updated_ts)
SELECT ((@wallet_id_start_ms - @wallet_snowflake_epoch_ms + ((c.ordinal - 1) DIV @wallet_snowflake_sequence_capacity)) << @wallet_snowflake_time_shift)
       | (@wallet_snowflake_node << @wallet_snowflake_node_shift)
       | ((c.ordinal - 1) MOD @wallet_snowflake_sequence_capacity),
       c.uid, @wallet_asset_currency, @wallet_currency, 0, 0, @wallet_status_normal, 0, @wallet_initialized_ts, @wallet_initialized_ts
  FROM wallet_backfill_candidates c
 ORDER BY c.ordinal;
SET @wallet_inserted_rows = ROW_COUNT();

INSERT INTO wallet_security (uid, pay_password_hash, password_ver, created_ts, updated_ts)
SELECT u.uid, '', 0, @wallet_initialized_ts, @wallet_initialized_ts
  FROM user_account u
  LEFT JOIN wallet_security s ON s.uid = u.uid
 WHERE u.deleted_ts = 0 AND s.uid IS NULL
 ORDER BY u.uid;
SET @wallet_security_inserted_rows = ROW_COUNT();
COMMIT;

DROP TEMPORARY TABLE wallet_backfill_candidates;
SELECT @wallet_inserted_rows AS wallets_created, @wallet_security_inserted_rows AS security_records_created;
