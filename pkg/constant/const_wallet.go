package constant

// 钱包首期只开放CNY货币，其他资产不会按零值自动回退。
const WalletCurrency = "CNY"

const (
	WalletOrderRecharge uint32 = 1 // 钱包充值订单。
	WalletOrderPending  uint32 = 0 // 充值未提交支付结果。
	WalletOrderPaid     uint32 = 1 // 充值已支付并入账。
	WalletPaymentPaid   uint32 = 2 // 模拟支付成功。
)

const (
	WalletAssetCurrency uint32 = 1 // 货币资产。
	WalletDisabled      uint32 = 0 // 禁用；系统入账规则单独判断。
	WalletNormal        uint32 = 1 // 可正常收支。
	WalletSpendLimited  uint32 = 2 // 限制用户支出，允许原业务系统退回。
)

const (
	TransferWaiting        uint32 = 1 // 已出资，待领取。
	TransferReceived       uint32 = 2 // 已领取。
	TransferReturning      uint32 = 3 // 退回已受理，尚未到账。
	TransferReturned       uint32 = 4 // 已实际退回。
	TransferRefundReceiver uint32 = 1 // 收款人主动退还。
	TransferRefundExpired  uint32 = 2 // 超时退回。
)

const (
	EnvelopeAvailable     uint32 = 1   // 已出资，可领取。
	EnvelopeClaimed       uint32 = 2   // 已领完。
	EnvelopeReturning     uint32 = 3   // 待退回。
	EnvelopeReturned      uint32 = 4   // 已退回。
	EnvelopeEqual         uint32 = 1   // 等额。
	EnvelopeRandom        uint32 = 2   // 预分配随机金额。
	EnvelopePrivate       uint32 = 1   // 私聊对方。
	EnvelopeGroupAll      uint32 = 2   // 发出时群内成员，领取时仍需有效成员资格。
	EnvelopeGroupSelected uint32 = 3   // 群内指定单个成员的专属红包。
	EnvelopeMaximumShares uint32 = 200 // 单个红包最多份数。
)

const (
	WalletBizEnvelopePay     uint32 = iota + 1 // 红包出资。
	WalletBizEnvelopeClaim                     // 红包领取。
	WalletBizEnvelopeReturn                    // 红包退回。
	WalletBizRecharge                          // 充值入账。
	WalletBizPaymentRefund                     // 外部支付退款，当前不开放。
	WalletBizAdjustment                        // 人工调账，当前不开放。
	WalletBizWithdrawal                        // 测试提现。
	WalletBizTransferPay                       // 转账出资。
	WalletBizTransferReceive                   // 转账领取。
	WalletBizTransferReturn                    // 转账退回。
)

const (
	WalletEntryCredit          uint32 = 3 // 可用入账。
	WalletEntryDebit           uint32 = 5 // 可用扣款。
	WalletEventEnvelopePay     uint32 = 1 // 红包出资完成。
	WalletEventEnvelopeClaim   uint32 = 2 // 红包领取完成。
	WalletEventEnvelopeReturn  uint32 = 3 // 红包退回完成。
	WalletEventRecharge        uint32 = 4 // 充值完成。
	WalletEventWithdrawal      uint32 = 5 // 测试提现完成。
	WalletEventTransferPay     uint32 = 6 // 转账出资完成。
	WalletEventTransferReceive uint32 = 7 // 转账领取完成。
	WalletEventTransferReturn  uint32 = 8 // 转账退回完成。
	WalletPaymentSimulated     uint32 = 5 // 仅测试模拟渠道。
	WalletRequestUnknown       uint32 = 0 // 主库尚未确认原动作。
	WalletRequestCommitted     uint32 = 1 // 原动作已提交，不代表整个业务终结。
)

const (
	ReturnCompleted uint32 = 1 // 本单已实际退回。
	ReturnSettled   uint32 = 2 // 已领取/领完，无需退回。
	ReturnNotDue    uint32 = 3 // 未到期或未到重试时间。
	ReturnContended uint32 = 4 // 未取得业务锁，后续补偿。
)

// 对外钱包与红包业务拒绝码；基础设施故障返回gRPC error。
const (
	WalletResultInvalid           int32 = 6001 // 非法业务参数。
	WalletResultNotInitialized    int32 = 6002 // 钱包或安全记录未初始化。
	WalletResultPasswordRequired  int32 = 6003 // 尚未设置支付密码。
	WalletResultPasswordIncorrect int32 = 6004 // 支付密码错误。
	WalletResultPasswordLocked    int32 = 6005 // 支付密码验证暂时锁定。
	WalletResultInsufficient      int32 = 6006 // 可用余额不足。
	WalletResultForbidden         int32 = 6007 // 归属、资格或钱包状态拒绝。
	WalletResultConflict          int32 = 6008 // 原请求键参数或凭证版本冲突。
	WalletResultExpired           int32 = 6009 // 超过有效期。
	WalletResultSettled           int32 = 6010 // 业务已通过其他路径结算。
	WalletResultProcessing        int32 = 6011 // 缓存未就绪或份额仍在处理。
	WalletResultUnavailable       int32 = 6012 // 尚未开放的资金场景。
	WalletResultOverflow          int32 = 6013 // 钱包累计金额超出上限。
)
