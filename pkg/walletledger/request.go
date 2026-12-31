package walletledger

import (
	"crypto/sha256"
	"encoding/hex"
	"github.com/bytedance/sonic"
	"regexp"
)

var requestUUID = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[1-5][0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$`)

// ValidRequestID拒绝改写原键；业务唯一键按原始36字节保存。
func ValidRequestID(value string) bool { return requestUUID.MatchString(value) }

// RequestHash仅接收调用方明确组织的语义结构，不包含密码、时间或新生成业务ID。
func RequestHash(value any) (string, error) {
	data, err := sonic.Marshal(value)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:]), nil
}
