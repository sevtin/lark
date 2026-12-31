package service

import (
	"crypto/rand"
	"errors"
	"io"
	"math/big"

	"lark/domain/po"
	"lark/pkg/constant"
)

// allocateShares在出资事务前一次性分配，结算及缓存重建只使用持久化的份额。
func allocateShares(id uint64, amount uint64, count uint32, kind uint32, random io.Reader) ([]*po.RedEnvelopeShare, error) {
	if count == 0 || count > constant.EnvelopeMaximumShares || amount < uint64(count) {
		return nil, errors.New("invalid envelope amount or share count")
	}
	if kind == constant.EnvelopeEqual && amount%uint64(count) != 0 {
		return nil, errors.New("equal envelope amount must divide evenly")
	}
	remaining := amount
	shares := make([]*po.RedEnvelopeShare, 0, count)
	for number := uint32(1); number <= count; number++ {
		left := uint64(count - number + 1)
		value := remaining
		if left > 1 {
			value = amount / uint64(count)
			if kind == constant.EnvelopeRandom {
				// 双倍均值，保留后续每份至少一分；中间值不超过MaxInt64。
				maximum := (remaining/left)*2 + (remaining%left)*2/left
				if cap := remaining - (left - 1); maximum > cap {
					maximum = cap
				}
				n, err := rand.Int(random, new(big.Int).SetUint64(maximum))
				if err != nil {
					return nil, err
				}
				value = n.Uint64() + 1
			}
		}
		shares = append(shares, &po.RedEnvelopeShare{EnvelopeID: id, ShareNo: number, Amount: value})
		remaining -= value
	}
	return shares, nil
}
