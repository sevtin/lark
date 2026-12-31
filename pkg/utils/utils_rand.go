package utils

import (
	"crypto/rand"
	"errors"
	"io"
	"math/big"
	"strconv"
)

// RandomDigits returns cryptographically random decimal digits.
func RandomDigits(length int) (string, error) {
	return randomDigits(rand.Reader, length)
}

func randomDigits(entropy io.Reader, length int) (string, error) {
	if length < 0 {
		return "", errors.New("length must be nonnegative")
	}
	digits := make([]byte, length)
	radix := big.NewInt(10)
	for i := range digits {
		n, err := rand.Int(entropy, radix)
		if err != nil {
			return "", err
		}
		digits[i] = '0' + byte(n.Int64())
	}
	return string(digits), nil
}

// VerificationCode returns a six-digit code with a nonzero first digit.
func VerificationCode() (string, error) {
	return verificationCode(rand.Reader)
}

func verificationCode(entropy io.Reader) (string, error) {
	const minVerificationCode = 100_000
	const maxVerificationCode = 999_999
	n, err := rand.Int(entropy, big.NewInt(maxVerificationCode-minVerificationCode+1))
	if err != nil {
		return "", err
	}
	return strconv.FormatInt(n.Int64()+minVerificationCode, 10), nil
}
