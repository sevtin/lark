package funding

import "time"

const (
	ReturnProcessingBudget = 2 * time.Second
	ReturnRetryWriteBudget = time.Second
	// ReturnAttemptLease覆盖一次结算及失败回写预算；崩溃后由原单到期重试。
	ReturnAttemptLease  = ReturnProcessingBudget + ReturnRetryWriteBudget
	returnRetryBase     = 5 * time.Second
	returnRetryMaximum  = 5 * time.Minute
	returnRetryMaxShift = 6
)

// RetryAt使用有上限指数退避；业务ID确定的抖动避免同批失败同时重试。
func RetryAt(now uint64, count uint32, bizID uint64) uint64 {
	shift := count
	if shift > returnRetryMaxShift {
		shift = returnRetryMaxShift
	}
	delay := returnRetryBase * time.Duration(uint64(1)<<shift)
	if delay > returnRetryMaximum {
		delay = returnRetryMaximum
	}
	jitter := time.Duration(bizID%uint64(time.Second.Milliseconds())) * time.Millisecond
	return now + uint64((delay + jitter).Milliseconds())
}
