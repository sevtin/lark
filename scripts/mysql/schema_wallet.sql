-- MySQL 8.0：钱包、转账与红包表，保存在chat库；空库初始化包含本文件。
-- 只创建缺失表，不升级已有结构；已有库须单独编写增量迁移。
-- 整数金额使用最小资产单位：货币为分，其他资产为个/点；时间统一Unix毫秒。
-- 金额及余额总和不得超过有符号BIGINT上限，便于有符号流水运算；由程序校验。
-- ID使用雪花ID，不新增外键或CHECK；资金记录不软删除，业务唯一键不释放。
-- request_id按36字节精确比较；业务层只接受36字符小写规范UUID，不自动裁剪空白或改写大小写。
-- NOT NULL字段均显式设置默认值；0和空字符串不代替业务必填校验，JSON对象默认值要求MySQL 8.0.13及以上。
-- 发包一次扣款转入红包待分配资金，领取不再修改发送钱包；红包资金不计入钱包冻结余额。
-- 发包时持久化每份金额，Redis List保存份号及金额供预领取；钱包入账成功才计为领取。
-- 每个红包只退回一次剩余金额，退回结果及重试状态保存在主单，不另建一对一内部退回表。
-- 红包、转账的待分配资金独立于用户冻结余额；业务状态、余额、流水及outbox同库同事务提交。
-- 当前充值与提现为测试模拟；真实渠道提现不在本方案范围。流水只追加，纠错另记冲正。
-- 到期处理使用Redis Key过期监听、按业务ID分布式锁及scheduler补偿；MySQL主单锁和唯一键仍为资金防重依据。
-- 状态机、锁顺序、守恒关系及外部支付边界见wallet_design.md。
USE `chat`;

CREATE TABLE IF NOT EXISTS `wallet` (
  `wallet_id` bigint unsigned NOT NULL DEFAULT '0' COMMENT '钱包ID，雪花ID',
  `uid` bigint unsigned NOT NULL DEFAULT '0' COMMENT '所属用户UID',
  `asset_type` tinyint unsigned NOT NULL DEFAULT '0' COMMENT '1:货币 2:钻石 3:金币 4:银币 5:铜币 6:积分',
  `currency` char(3) CHARACTER SET ascii COLLATE ascii_bin NOT NULL DEFAULT '' COMMENT '货币使用ISO 4217代码，如CNY；非货币资产为空字符串',
  `balance` bigint unsigned NOT NULL DEFAULT '0' COMMENT '可用余额，最小资产单位，不含冻结金额',
  `frozen_amount` bigint unsigned NOT NULL DEFAULT '0' COMMENT '冻结余额，最小资产单位，用于充值退款等；不含已支付红包资金',
  `status` tinyint unsigned NOT NULL DEFAULT '1' COMMENT '0:禁用 1:正常 2:限制用户支出；系统解冻及结算另按业务规则处理',
  `ver` bigint unsigned NOT NULL DEFAULT '0' COMMENT '余额版本，每条本钱包流水对应一次递增',
  `created_ts` bigint unsigned NOT NULL DEFAULT '0' COMMENT '创建时间，毫秒',
  `updated_ts` bigint unsigned NOT NULL DEFAULT '0' COMMENT '更新时间，毫秒',
  PRIMARY KEY (`wallet_id`),
  UNIQUE KEY `uniq_uid_asset` (`uid`,`asset_type`,`currency`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COMMENT='用户资产钱包，同用户同资产同币种唯一';

CREATE TABLE IF NOT EXISTS `wallet_security` (
  `uid` bigint unsigned NOT NULL DEFAULT '0' COMMENT '用户UID，一人一条，与资产钱包分离',
  `pay_password_hash` varchar(255) CHARACTER SET ascii COLLATE ascii_bin NOT NULL DEFAULT '' COMMENT '带盐自描述慢哈希，含算法及参数；空字符串:未设置',
  `password_ver` bigint unsigned NOT NULL DEFAULT '0' COMMENT '支付凭证版本，设置或重置时递增',
  `created_ts` bigint unsigned NOT NULL DEFAULT '0' COMMENT '创建时间，毫秒',
  `updated_ts` bigint unsigned NOT NULL DEFAULT '0' COMMENT '更新时间，毫秒',
  PRIMARY KEY (`uid`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COMMENT='用户支付凭证，不保存明文或无盐快速摘要';

CREATE TABLE IF NOT EXISTS `red_envelope` (
  `envelope_id` bigint unsigned NOT NULL DEFAULT '0' COMMENT '红包ID，雪花ID',
  `sender_uid` bigint unsigned NOT NULL DEFAULT '0' COMMENT '发送人UID',
  `sender_wallet_id` bigint unsigned NOT NULL DEFAULT '0' COMMENT '出资钱包ID，资产类型及币种以钱包为准',
  `request_id` varbinary(36) NOT NULL DEFAULT '' COMMENT '36字符小写规范UUID，发送请求幂等键，同发送人唯一，重试不得换号',
  `request_hash` char(64) CHARACTER SET ascii COLLATE ascii_bin NOT NULL DEFAULT '' COMMENT '规范化业务参数SHA-256摘要，同请求键不得更换参数',
  `conv_id` bigint unsigned NOT NULL DEFAULT '0' COMMENT '所属会话ID，关联conversation.conv_id',
  `sender_platform` tinyint unsigned NOT NULL DEFAULT '0' COMMENT '发送平台，沿用消息平台枚举；0:未知',
  `envelope_type` tinyint unsigned NOT NULL DEFAULT '0' COMMENT '分配方式；1:等额 2:随机',
  `receiver_type` tinyint unsigned NOT NULL DEFAULT '0' COMMENT '领取范围；1:私聊对方 2:群内有效成员 3:群内指定成员',
  `total_amount` bigint unsigned NOT NULL DEFAULT '0' COMMENT '总金额，最小资产单位，必须为正',
  `total_count` int unsigned NOT NULL DEFAULT '0' COMMENT '总份数，必须为正',
  `remaining_amount` bigint unsigned NOT NULL DEFAULT '0' COMMENT '已支付且尚未领取或退回的待分配资金；未支付和已结束为0',
  `remaining_count` int unsigned NOT NULL DEFAULT '0' COMMENT '已支付且尚未领取或退回的份数；未支付和已结束为0',
  `refunded_amount` bigint unsigned NOT NULL DEFAULT '0' COMMENT '实际成功退回原出资钱包的金额；0:尚未退回，状态4时保存最终金额',
  `refunded_count` int unsigned NOT NULL DEFAULT '0' COMMENT '实际成功退回的未领取份数；0:尚未退回，状态4时保存最终份数',
  `wishing` varchar(128) NOT NULL DEFAULT '恭喜发财' COMMENT '祝福语',
  `status` tinyint unsigned NOT NULL DEFAULT '0' COMMENT '0:待支付 1:可领取 2:已领完 3:待退回 4:已退回 5:已关闭且未支付',
  `expires_ts` bigint unsigned NOT NULL DEFAULT '0' COMMENT '领取截止时间，毫秒，必须为正；到期即禁止领取，不依赖扫描器',
  `retry_count` int unsigned NOT NULL DEFAULT '0' COMMENT '退回执行重试次数，仅待退回状态使用',
  `next_retry_ts` bigint unsigned NOT NULL DEFAULT '0' COMMENT '下次退回执行时间，毫秒；0:可立即执行，仅状态3使用',
  `paid_ts` bigint unsigned NOT NULL DEFAULT '0' COMMENT '出资钱包扣款成功时间，毫秒；0:未支付',
  `finished_ts` bigint unsigned NOT NULL DEFAULT '0' COMMENT '领完、退回或关闭的终态时间，毫秒；0:未结束',
  `created_ts` bigint unsigned NOT NULL DEFAULT '0' COMMENT '创建时间，毫秒',
  `updated_ts` bigint unsigned NOT NULL DEFAULT '0' COMMENT '更新时间，毫秒',
  PRIMARY KEY (`envelope_id`),
  UNIQUE KEY `uniq_sender_request` (`sender_uid`,`request_id`),
  KEY `idx_sender_envelopes` (`sender_uid`,`created_ts`,`envelope_id`),
  KEY `idx_conv_envelopes` (`conv_id`,`created_ts`,`envelope_id`),
  KEY `idx_wallet_envelopes` (`sender_wallet_id`,`status`,`envelope_id`),
  KEY `idx_expiring_envelopes` (`status`,`expires_ts`,`envelope_id`),
  KEY `idx_returning_envelopes` (`status`,`next_retry_ts`,`envelope_id`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COMMENT='红包主单，保存待分配资金、一次剩余金额退回及重试状态';

CREATE TABLE IF NOT EXISTS `red_envelope_share` (
  `envelope_id` bigint unsigned NOT NULL DEFAULT '0' COMMENT '红包ID',
  `share_no` int unsigned NOT NULL DEFAULT '0' COMMENT '红包内份号，从1开始连续编号，出资后不变',
  `amount` bigint unsigned NOT NULL DEFAULT '0' COMMENT '预分配金额，最小资产单位，必须为正，出资后不变',
  PRIMARY KEY (`envelope_id`,`share_no`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COMMENT='红包预分配明细，按份数生成，不提前绑定领取人';

CREATE TABLE IF NOT EXISTS `red_envelope_receiver` (
  `envelope_id` bigint unsigned NOT NULL DEFAULT '0' COMMENT '红包ID',
  `receiver_uid` bigint unsigned NOT NULL DEFAULT '0' COMMENT '允许领取的UID，仅私聊对方及群内指定成员写入',
  `created_ts` bigint unsigned NOT NULL DEFAULT '0' COMMENT '名单创建时间，毫秒，支付前确定且随后不可修改',
  PRIMARY KEY (`envelope_id`,`receiver_uid`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COMMENT='领取白名单，不为全群红包展开成员';

CREATE TABLE IF NOT EXISTS `red_envelope_claim` (
  `claim_id` bigint unsigned NOT NULL DEFAULT '0' COMMENT '领取ID，雪花ID，同时作为接收钱包入账流水业务ID',
  `envelope_id` bigint unsigned NOT NULL DEFAULT '0' COMMENT '红包ID',
  `share_no` int unsigned NOT NULL DEFAULT '0' COMMENT '实际领取份号，关联红包预分配明细，必须为正',
  `receiver_uid` bigint unsigned NOT NULL DEFAULT '0' COMMENT '领取人UID，同一红包仅成功领取一次',
  `receiver_wallet_id` bigint unsigned NOT NULL DEFAULT '0' COMMENT '入账钱包ID，必须与出资钱包同资产同币种',
  `amount` bigint unsigned NOT NULL DEFAULT '0' COMMENT '实际领取金额，最小资产单位，必须为正',
  `claimed_ts` bigint unsigned NOT NULL DEFAULT '0' COMMENT '成功领取时间，毫秒',
  PRIMARY KEY (`claim_id`),
  UNIQUE KEY `uniq_envelope_receiver` (`envelope_id`,`receiver_uid`),
  UNIQUE KEY `uniq_envelope_share` (`envelope_id`,`share_no`),
  KEY `idx_receiver_claims` (`receiver_uid`,`claimed_ts`,`claim_id`),
  KEY `idx_envelope_claims` (`envelope_id`,`claimed_ts`,`claim_id`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COMMENT='成功领取明细，与红包余额扣减及接收钱包入账同事务写入';

-- 测试提现只保存成功事实；失败不扣款，不创建成功单，不代表外部渠道已出款。
CREATE TABLE IF NOT EXISTS `wallet_withdrawal` (
  `withdrawal_id` bigint unsigned NOT NULL DEFAULT '0' COMMENT '测试提现ID，雪花ID',
  `uid` bigint unsigned NOT NULL DEFAULT '0' COMMENT '提现用户UID，与扣款钱包归属一致',
  `wallet_id` bigint unsigned NOT NULL DEFAULT '0' COMMENT '实际扣款的货币钱包ID，币种以钱包为准',
  `request_id` varbinary(36) NOT NULL DEFAULT '' COMMENT '36字符小写规范UUID，提现请求幂等键，同用户唯一，重试复用原键',
  `request_hash` char(64) CHARACTER SET ascii COLLATE ascii_bin NOT NULL DEFAULT '' COMMENT '规范化钱包及金额等语义参数摘要，同请求键必须一致',
  `amount` bigint unsigned NOT NULL DEFAULT '0' COMMENT '成功扣款金额，最小货币单位，必须为正',
  `created_ts` bigint unsigned NOT NULL DEFAULT '0' COMMENT '测试提现成功时间，毫秒，与扣款及流水同事务提交',
  PRIMARY KEY (`withdrawal_id`),
  UNIQUE KEY `uniq_uid_request` (`uid`,`request_id`),
  KEY `idx_wallet_withdrawals` (`wallet_id`,`created_ts`,`withdrawal_id`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COMMENT='测试提现成功记录，真实渠道提现需另行设计';

-- 转账只保存已出资记录：创建、发送人扣款、扣款流水及outbox同事务提交。
-- 待领取或待退回时，amount为本单在途资金；已领取或已退回时在途资金为0。
-- 收款人可在收款前主动退还；发送成功24小时未收款自动退回，两种触发来源分别记录。
CREATE TABLE IF NOT EXISTS `wallet_transfer` (
  `transfer_id` bigint unsigned NOT NULL DEFAULT '0' COMMENT '转账ID，雪花ID',
  `sender_uid` bigint unsigned NOT NULL DEFAULT '0' COMMENT '转账发送人UID',
  `receiver_uid` bigint unsigned NOT NULL DEFAULT '0' COMMENT '唯一收款人UID，由服务端核验会话及关系权限',
  `sender_wallet_id` bigint unsigned NOT NULL DEFAULT '0' COMMENT '出资钱包ID，所属用户、资产和币种由服务端核验',
  `receiver_wallet_id` bigint unsigned NOT NULL DEFAULT '0' COMMENT '实际入账钱包ID；0:尚未领取，领取成功后固定',
  `request_id` varbinary(36) NOT NULL DEFAULT '' COMMENT '36字符小写规范UUID，发起转账请求幂等键，同发送人唯一',
  `request_hash` char(64) CHARACTER SET ascii COLLATE ascii_bin NOT NULL DEFAULT '' COMMENT '规范化会话、收款人、钱包、金额及备注等语义参数摘要',
  `conv_id` bigint unsigned NOT NULL DEFAULT '0' COMMENT '转账所属会话ID，不作为会话访问权限的证明',
  `sender_platform` tinyint unsigned NOT NULL DEFAULT '0' COMMENT '发送平台，沿用消息平台枚举；0:未知',
  `amount` bigint unsigned NOT NULL DEFAULT '0' COMMENT '转账总金额，最小货币单位，必须为正，整笔领取或退回',
  `remark` varchar(255) NOT NULL DEFAULT '' COMMENT '转账备注，不保存支付密码等凭证',
  `transfer_status` tinyint unsigned NOT NULL DEFAULT '1' COMMENT '1:待领取 2:已领取 3:退回已受理 4:已退回；没有未出资记录',
  `expires_ts` bigint unsigned NOT NULL DEFAULT '0' COMMENT '确认收款截止时间，毫秒；出资成功时间加24小时，由服务端生成',
  `received_ts` bigint unsigned NOT NULL DEFAULT '0' COMMENT '收款钱包成功入账时间，毫秒；0:未领取',
  `refund_type` tinyint unsigned NOT NULL DEFAULT '0' COMMENT '0:未受理退回 1:收款人主动退还 2:超时未收款自动退回；仅首次受理写入',
  `refund_requested_ts` bigint unsigned NOT NULL DEFAULT '0' COMMENT '首次退回受理时间，毫秒；0:未受理，不因触发来源变化或重试改写',
  `refunded_ts` bigint unsigned NOT NULL DEFAULT '0' COMMENT '原出资钱包成功入账时间，毫秒；0:未退回',
  `retry_count` int unsigned NOT NULL DEFAULT '0' COMMENT '已受理退回的执行重试次数，仅状态3使用',
  `next_retry_ts` bigint unsigned NOT NULL DEFAULT '0' COMMENT '下次退回执行时间，毫秒；0:可立即执行',
  `created_ts` bigint unsigned NOT NULL DEFAULT '0' COMMENT '转账出资成功时间，毫秒',
  `updated_ts` bigint unsigned NOT NULL DEFAULT '0' COMMENT '更新时间，毫秒',
  PRIMARY KEY (`transfer_id`),
  UNIQUE KEY `uniq_sender_request` (`sender_uid`,`request_id`),
  KEY `idx_sender_transfers` (`sender_uid`,`created_ts`,`transfer_id`),
  KEY `idx_receiver_transfers` (`receiver_uid`,`created_ts`,`transfer_id`),
  KEY `idx_wallet_transfers` (`sender_wallet_id`,`transfer_status`,`transfer_id`),
  KEY `idx_expiring_transfers` (`transfer_status`,`expires_ts`,`transfer_id`),
  KEY `idx_returning_transfers` (`transfer_status`,`next_retry_ts`,`transfer_id`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COMMENT='已出资的单人转账及在途资金，整笔领取或退回';

CREATE TABLE IF NOT EXISTS `wallet_flow` (
  `flow_id` bigint unsigned NOT NULL DEFAULT '0' COMMENT '流水ID，雪花ID',
  `wallet_id` bigint unsigned NOT NULL DEFAULT '0' COMMENT '变更钱包ID，用户及资产以钱包为准',
  `biz_type` tinyint unsigned NOT NULL DEFAULT '0' COMMENT '1:红包支付 2:红包领取 3:红包退回 4:支付入账 5:支付退款 6:人工调账 7:测试提现 8:转账出资 9:转账领取 10:转账退回',
  `biz_id` bigint unsigned NOT NULL DEFAULT '0' COMMENT '按biz_type关联业务ID；1和3为envelope_id，2为claim_id，4为payment_id，5为refund_id，6为调账ID，7为withdrawal_id，8至10为transfer_id',
  `entry_type` tinyint unsigned NOT NULL DEFAULT '0' COMMENT '1:冻结 2:扣除冻结 3:可用入账 4:解冻 5:可用扣款',
  `balance_delta` bigint NOT NULL DEFAULT '0' COMMENT '可用余额增减量，正增负减，最小资产单位',
  `frozen_delta` bigint NOT NULL DEFAULT '0' COMMENT '冻结余额增减量，正增负减，最小资产单位',
  `balance_before` bigint unsigned NOT NULL DEFAULT '0' COMMENT '变更前可用余额',
  `balance_after` bigint unsigned NOT NULL DEFAULT '0' COMMENT '变更后可用余额',
  `frozen_before` bigint unsigned NOT NULL DEFAULT '0' COMMENT '变更前冻结余额',
  `frozen_after` bigint unsigned NOT NULL DEFAULT '0' COMMENT '变更后冻结余额',
  `wallet_ver` bigint unsigned NOT NULL DEFAULT '0' COMMENT '本条流水提交后的wallet.ver，必须为正',
  `description` varchar(500) NOT NULL DEFAULT '' COMMENT '业务说明，不保存密码、令牌或完整支付回调',
  `created_ts` bigint unsigned NOT NULL DEFAULT '0' COMMENT '记账时间，毫秒',
  PRIMARY KEY (`flow_id`),
  UNIQUE KEY `uniq_biz_entry` (`wallet_id`,`biz_type`,`biz_id`,`entry_type`),
  UNIQUE KEY `uniq_wallet_ver` (`wallet_id`,`wallet_ver`),
  KEY `idx_wallet_flows` (`wallet_id`,`created_ts`,`flow_id`),
  KEY `idx_biz_flows` (`biz_type`,`biz_id`,`flow_id`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COMMENT='已提交钱包流水，只追加，红包在途资金通过主单和收退明细核对';

CREATE TABLE IF NOT EXISTS `wallet_order` (
  `order_id` bigint unsigned NOT NULL DEFAULT '0' COMMENT '订单ID，雪花ID，对外订单号使用其十进制字符串',
  `uid` bigint unsigned NOT NULL DEFAULT '0' COMMENT '下单用户UID',
  `request_id` varbinary(36) NOT NULL DEFAULT '' COMMENT '36字符小写规范UUID，下单请求幂等键，同用户唯一',
  `request_hash` char(64) CHARACTER SET ascii COLLATE ascii_bin NOT NULL DEFAULT '' COMMENT '规范化下单参数SHA-256摘要，同键重试必须一致',
  `order_type` tinyint unsigned NOT NULL DEFAULT '0' COMMENT '1:钱包充值 2:商品购买',
  `wallet_id` bigint unsigned NOT NULL DEFAULT '0' COMMENT '充值入账钱包ID；商品购买为0，充值不得为0',
  `currency` char(3) CHARACTER SET ascii COLLATE ascii_bin NOT NULL DEFAULT '' COMMENT '支付币种，ISO 4217代码',
  `total_amount` bigint unsigned NOT NULL DEFAULT '0' COMMENT '优惠前总金额，分',
  `discount_amount` bigint unsigned NOT NULL DEFAULT '0' COMMENT '优惠总金额，分，不得大于总金额',
  `payable_amount` bigint unsigned NOT NULL DEFAULT '0' COMMENT '应付金额，分，等于total_amount-discount_amount',
  `paid_amount` bigint unsigned NOT NULL DEFAULT '0' COMMENT '实付金额，分，成功后取自可信支付结果',
  `paid_payment_id` bigint unsigned NOT NULL DEFAULT '0' COMMENT '本订单接受的支付尝试ID；0:尚未接受，额外成功尝试另行退款',
  `refunded_amount` bigint unsigned NOT NULL DEFAULT '0' COMMENT '已成功退款金额，分，不得超过实付金额',
  `status` tinyint unsigned NOT NULL DEFAULT '0' COMMENT '0:待支付 1:已支付 2:已关闭 3:部分退款 4:全部退款；异常迟到支付须查询并退款',
  `source_platform` tinyint unsigned NOT NULL DEFAULT '0' COMMENT '下单平台，沿用项目平台枚举；0:未知',
  `gift_points` bigint unsigned NOT NULL DEFAULT '0' COMMENT '成功支付获赠积分，退款扣回规则由业务定义',
  `gift_growth` bigint unsigned NOT NULL DEFAULT '0' COMMENT '成功支付获赠成长值',
  `subject` varchar(256) NOT NULL DEFAULT '' COMMENT '订单标题',
  `remark` varchar(500) NOT NULL DEFAULT '' COMMENT '订单备注',
  `expires_ts` bigint unsigned NOT NULL DEFAULT '0' COMMENT '支付截止时间，毫秒',
  `paid_ts` bigint unsigned NOT NULL DEFAULT '0' COMMENT '支付成功时间，毫秒；0:未支付',
  `closed_ts` bigint unsigned NOT NULL DEFAULT '0' COMMENT '关闭时间，毫秒；0:未关闭',
  `created_ts` bigint unsigned NOT NULL DEFAULT '0' COMMENT '创建时间，毫秒',
  `updated_ts` bigint unsigned NOT NULL DEFAULT '0' COMMENT '更新时间，毫秒',
  PRIMARY KEY (`order_id`),
  UNIQUE KEY `uniq_uid_request` (`uid`,`request_id`),
  KEY `idx_uid_orders` (`uid`,`created_ts`,`order_id`),
  KEY `idx_expiring_orders` (`status`,`expires_ts`,`order_id`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COMMENT='充值或商品订单，与支付尝试分离，不用于内部红包结算';

CREATE TABLE IF NOT EXISTS `wallet_order_item` (
  `item_id` bigint unsigned NOT NULL DEFAULT '0' COMMENT '订单项ID，雪花ID',
  `order_id` bigint unsigned NOT NULL DEFAULT '0' COMMENT '所属订单ID',
  `spu_id` bigint unsigned NOT NULL DEFAULT '0' COMMENT '商品SPU ID快照',
  `spu_name` varchar(200) NOT NULL DEFAULT '' COMMENT '商品SPU名称快照',
  `spu_image` varchar(512) NOT NULL DEFAULT '' COMMENT '商品SPU图片快照',
  `category_id` bigint unsigned NOT NULL DEFAULT '0' COMMENT '商品分类ID快照',
  `sku_id` bigint unsigned NOT NULL DEFAULT '0' COMMENT '商品SKU ID快照',
  `sku_name` varchar(200) NOT NULL DEFAULT '' COMMENT '商品SKU名称快照',
  `sku_image` varchar(512) NOT NULL DEFAULT '' COMMENT '商品SKU图片快照',
  `unit_price` bigint unsigned NOT NULL DEFAULT '0' COMMENT '商品单价，分，币种取自订单',
  `quantity` int unsigned NOT NULL DEFAULT '0' COMMENT '购买数量，必须为正',
  `sku_attrs` json DEFAULT NULL COMMENT '商品规格快照；NULL:无规格',
  `promotion_amount` bigint unsigned NOT NULL DEFAULT '0' COMMENT '活动优惠分摊金额，分',
  `coupon_amount` bigint unsigned NOT NULL DEFAULT '0' COMMENT '优惠券分摊金额，分',
  `points_amount` bigint unsigned NOT NULL DEFAULT '0' COMMENT '积分抵扣分摊金额，分',
  `payable_amount` bigint unsigned NOT NULL DEFAULT '0' COMMENT '本项应付金额，分，单价乘数量减去优惠',
  `gift_points` bigint unsigned NOT NULL DEFAULT '0' COMMENT '本项赠送积分',
  `gift_growth` bigint unsigned NOT NULL DEFAULT '0' COMMENT '本项赠送成长值',
  `created_ts` bigint unsigned NOT NULL DEFAULT '0' COMMENT '创建时间，毫秒',
  PRIMARY KEY (`item_id`),
  KEY `idx_order_items` (`order_id`,`item_id`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COMMENT='订单项信息';

CREATE TABLE IF NOT EXISTS `wallet_payment` (
  `payment_id` bigint unsigned NOT NULL DEFAULT '0' COMMENT '支付尝试ID，雪花ID，作为渠道商户支付单号',
  `order_id` bigint unsigned NOT NULL DEFAULT '0' COMMENT '所属订单ID，同一订单允许多次支付尝试',
  `request_id` varbinary(36) NOT NULL DEFAULT '' COMMENT '36字符小写规范UUID，创建支付尝试的请求幂等键，同订单唯一，网络重试复用原键',
  `pay_channel` tinyint unsigned NOT NULL DEFAULT '0' COMMENT '1:支付宝 2:微信 3:银联 4:PayPal 5:测试模拟，仅测试环境允许',
  `merchant_id` varchar(64) CHARACTER SET ascii COLLATE ascii_bin NOT NULL DEFAULT '' COMMENT '渠道商户账号标识，不保存密钥',
  `channel_trade_no` varchar(128) CHARACTER SET ascii COLLATE ascii_bin DEFAULT NULL COMMENT '渠道交易号；NULL:尚未取得，按渠道及商户唯一',
  `currency` char(3) CHARACTER SET ascii COLLATE ascii_bin NOT NULL DEFAULT '' COMMENT '支付币种，必须与订单一致',
  `amount` bigint unsigned NOT NULL DEFAULT '0' COMMENT '本次请求金额，分',
  `paid_amount` bigint unsigned NOT NULL DEFAULT '0' COMMENT '渠道确认实付金额，分',
  `status` tinyint unsigned NOT NULL DEFAULT '0' COMMENT '0:待发起 1:处理中或结果未知 2:成功 3:已关闭 4:明确失败；超时不得直接记失败',
  `channel_status` varchar(64) CHARACTER SET ascii COLLATE ascii_bin NOT NULL DEFAULT '' COMMENT '渠道原始状态，供查询及对账',
  `paid_ts` bigint unsigned NOT NULL DEFAULT '0' COMMENT '渠道确认成功时间，毫秒；0:未支付',
  `notified_ts` bigint unsigned NOT NULL DEFAULT '0' COMMENT '最近通过验签的回调时间，毫秒；0:无回调',
  `next_query_ts` bigint unsigned NOT NULL DEFAULT '0' COMMENT '下次主动查询时间，毫秒；0:可立即查询',
  `created_ts` bigint unsigned NOT NULL DEFAULT '0' COMMENT '创建时间，毫秒',
  `updated_ts` bigint unsigned NOT NULL DEFAULT '0' COMMENT '更新时间，毫秒',
  PRIMARY KEY (`payment_id`),
  UNIQUE KEY `uniq_order_request` (`order_id`,`request_id`),
  UNIQUE KEY `uniq_channel_trade` (`pay_channel`,`merchant_id`,`channel_trade_no`),
  KEY `idx_order_payments` (`order_id`,`payment_id`),
  KEY `idx_pending_payments` (`status`,`next_query_ts`,`payment_id`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COMMENT='外部支付尝试，重复成功须保留并退款，不覆盖历史';

CREATE TABLE IF NOT EXISTS `wallet_payment_refund` (
  `refund_id` bigint unsigned NOT NULL DEFAULT '0' COMMENT '退款ID，雪花ID，作为渠道商户退款单号',
  `payment_id` bigint unsigned NOT NULL DEFAULT '0' COMMENT '原支付尝试ID，支持多笔部分退款',
  `pay_channel` tinyint unsigned NOT NULL DEFAULT '0' COMMENT '原支付渠道快照，必须与wallet_payment一致',
  `merchant_id` varchar(64) CHARACTER SET ascii COLLATE ascii_bin NOT NULL DEFAULT '' COMMENT '原支付商户快照，用于渠道退款号唯一约束',
  `request_id` varbinary(36) NOT NULL DEFAULT '' COMMENT '36字符小写规范UUID，退款请求幂等键，同支付单唯一，重试复用原单',
  `refund_type` tinyint unsigned NOT NULL DEFAULT '0' COMMENT '1:正常订单退款 2:重复支付退回 3:已关闭订单的迟到支付退回',
  `wallet_id` bigint unsigned NOT NULL DEFAULT '0' COMMENT '本次退款实际冻结的钱包ID；0:无钱包入账故无需扣回，创建后不可变',
  `amount` bigint unsigned NOT NULL DEFAULT '0' COMMENT '退款金额，分，必须为正，不得超出可退款金额',
  `channel_refund_no` varchar(128) CHARACTER SET ascii COLLATE ascii_bin DEFAULT NULL COMMENT '渠道退款号；NULL:未取得，按原支付渠道及商户唯一',
  `status` tinyint unsigned NOT NULL DEFAULT '0' COMMENT '0:待处理 1:处理中或结果未知 2:成功 3:明确关闭 4:异常待处理；仅3释放占额，4保留已冻结资金',
  `channel_status` varchar(64) CHARACTER SET ascii COLLATE ascii_bin NOT NULL DEFAULT '' COMMENT '渠道原始退款状态，如PROCESSING、SUCCESS、CLOSED、ABNORMAL；不据此跳过业务状态核验',
  `reason` varchar(255) NOT NULL DEFAULT '' COMMENT '退款原因',
  `next_query_ts` bigint unsigned NOT NULL DEFAULT '0' COMMENT '下次提交或查询时间，毫秒；0:可立即执行',
  `refunded_ts` bigint unsigned NOT NULL DEFAULT '0' COMMENT '渠道确认成功时间，毫秒；0:未成功',
  `created_ts` bigint unsigned NOT NULL DEFAULT '0' COMMENT '创建时间，毫秒',
  `updated_ts` bigint unsigned NOT NULL DEFAULT '0' COMMENT '更新时间，毫秒',
  PRIMARY KEY (`refund_id`),
  UNIQUE KEY `uniq_payment_request` (`payment_id`,`request_id`),
  UNIQUE KEY `uniq_channel_refund` (`pay_channel`,`merchant_id`,`channel_refund_no`),
  KEY `idx_pending_refunds` (`status`,`next_query_ts`,`refund_id`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COMMENT='外部支付退款，与红包待分配资金退回分离';

CREATE TABLE IF NOT EXISTS `wallet_outbox` (
  `event_id` bigint unsigned NOT NULL DEFAULT '0' COMMENT '事件ID，雪花ID，供发布重试及消费去重',
  `event_type` tinyint unsigned NOT NULL DEFAULT '0' COMMENT '1:红包支付完成 2:红包领取完成 3:红包退回完成 4:充值入账完成 5:测试提现完成 6:转账出资完成 7:转账领取完成 8:转账退回完成',
  `biz_id` bigint unsigned NOT NULL DEFAULT '0' COMMENT '按event_type关联业务ID；1和3为envelope_id，2为claim_id，4为payment_id，5为withdrawal_id，6至8为transfer_id',
  `payload` json NOT NULL DEFAULT (JSON_OBJECT()) COMMENT '事件不可变快照，红包领取事件须含envelope_id和claim_id；不保存凭证或展开全群名单，协议接入时定义',
  `delivery_status` tinyint unsigned NOT NULL DEFAULT '0' COMMENT '0:待投递或租约中 1:已投递 2:暂停并告警，禁止静默丢弃',
  `available_ts` bigint unsigned NOT NULL DEFAULT '0' COMMENT '下次可抢占时间或租约到期时间，毫秒；0:可立即执行',
  `claim_token` binary(16) DEFAULT NULL COMMENT '每次抢占的新UUID，完成及重试须匹配此token，防止旧worker回写',
  `attempts` int unsigned NOT NULL DEFAULT '0' COMMENT '抢占尝试次数',
  `acked_ts` bigint unsigned NOT NULL DEFAULT '0' COMMENT '发布确认时间，毫秒；0:未确认，不表示客户端收到',
  `created_ts` bigint unsigned NOT NULL DEFAULT '0' COMMENT '与资金业务同事务创建的时间，毫秒',
  PRIMARY KEY (`event_id`),
  UNIQUE KEY `uniq_biz_event` (`event_type`,`biz_id`),
  KEY `idx_dispatch` (`delivery_status`,`available_ts`,`event_id`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COMMENT='钱包与红包资金事件发件箱，同资金事务落库，至少一次投递';
