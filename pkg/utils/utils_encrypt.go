package utils

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/md5"
	"crypto/rand"
	"crypto/rc4"
	"encoding/hex"
	"errors"
)

func MD5(value string) string {
	sum := md5.Sum([]byte(value))
	return hex.EncodeToString(sum[:])
}

// MD5Short returns the middle 16 hexadecimal characters of an MD5 digest.
func MD5Short(value string) string { return MD5(value)[8:24] }

// AESEncrypt uses the legacy AES-CFB format, with the IV prepended.
func AESEncrypt(key, plaintext []byte) ([]byte, error) {
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	ciphertext := make([]byte, aes.BlockSize+len(plaintext))
	iv := ciphertext[:aes.BlockSize]
	if _, err := rand.Read(iv); err != nil {
		return nil, err
	}
	cipher.NewCFBEncrypter(block, iv).XORKeyStream(ciphertext[aes.BlockSize:], plaintext)
	return ciphertext, nil
}

// AESDecrypt decodes AES-CFB without modifying the input.
func AESDecrypt(key, ciphertext []byte) ([]byte, error) {
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	if len(ciphertext) < aes.BlockSize {
		return nil, errors.New("ciphertext shorter than AES block size")
	}
	plaintext := make([]byte, len(ciphertext)-aes.BlockSize)
	cipher.NewCFBDecrypter(block, ciphertext[:aes.BlockSize]).XORKeyStream(plaintext, ciphertext[aes.BlockSize:])
	return plaintext, nil
}

// RC4Encrypt supports the legacy RC4 format.
func RC4Encrypt(value string, key []byte) (string, error) {
	cipher, err := rc4.NewCipher(key)
	if err != nil {
		return "", err
	}
	data := []byte(value)
	cipher.XORKeyStream(data, data)
	return hex.EncodeToString(data), nil
}

func RC4Decrypt(value string, key []byte) (string, error) {
	cipher, err := rc4.NewCipher(key)
	if err != nil {
		return "", err
	}
	data, err := hex.DecodeString(value)
	if err != nil {
		return "", err
	}
	cipher.XORKeyStream(data, data)
	return string(data), nil
}
