package repo

import "errors"

var (
	// ErrWalletRequestConflict 表示具体资金业务的用户请求唯一键冲突。
	ErrWalletRequestConflict = errors.New("funding request already exists")
	// ErrWalletStateChanged 表示调用方持有的资金状态或版本已变化。
	ErrWalletStateChanged = errors.New("funding state changed")
)
