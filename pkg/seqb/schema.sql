-- high_watermark 是已预留的序号上界，不是最后一条消息的序号。
CREATE TABLE IF NOT EXISTS `seq_namespaces` (
  `namespace` varchar(128) NOT NULL,
  `mode` varchar(6) NOT NULL,
  `block_size` bigint NOT NULL,
  PRIMARY KEY (`namespace`),
  CONSTRAINT `chk_seq_namespace_length` CHECK (CHAR_LENGTH(`namespace`) BETWEEN 1 AND 128),
  CONSTRAINT `chk_seq_mode` CHECK (`mode` IN ('fast', 'strict')),
  CONSTRAINT `chk_seq_block_size` CHECK (`block_size` BETWEEN 1 AND 9007199254740991)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_bin;

CREATE TABLE IF NOT EXISTS `seq_counters` (
  `namespace` varchar(128) NOT NULL,
  `conv_id` bigint unsigned NOT NULL,
  `high_watermark` bigint NOT NULL,
  `updated_at` timestamp(6) NOT NULL DEFAULT CURRENT_TIMESTAMP(6),
  PRIMARY KEY (`namespace`,`conv_id`),
  CONSTRAINT `fk_seq_counter_namespace` FOREIGN KEY (`namespace`) REFERENCES `seq_namespaces` (`namespace`),
  CONSTRAINT `chk_seq_high_watermark` CHECK (`high_watermark` BETWEEN 0 AND 9007199254740991)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_bin;
