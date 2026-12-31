// Package messagesync binds message read checkpoints to an account and data epoch.
package messagesync

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"strings"
	"time"
)

const tokenLifetime = 7 * 24 * time.Hour
const maxTokenSize = 4096

var ErrInvalidToken = errors.New("message checkpoint is invalid or expired")

type Checkpoint struct {
	Kind        string `json:"k"`
	UID         int64  `json:"u"`
	ConvID      uint64 `json:"c"`
	Epoch       string `json:"e"`
	Fingerprint string `json:"f"`
	Sequence    uint64 `json:"s"`
	After       uint64 `json:"a"`
	Through     uint64 `json:"t"`
	Lower       uint64 `json:"l"`
	Upper       uint64 `json:"h"`
	Forward     bool   `json:"d"`
	Expires     int64  `json:"x"`
}

type Tokens struct {
	key []byte
	now func() time.Time
}

func NewTokens(secret string) (*Tokens, error) {
	if secret == "" {
		return nil, errors.New("message checkpoint signing secret is empty")
	}
	return &Tokens{key: []byte("message-sync:" + secret), now: time.Now}, nil
}
func (t *Tokens) Encode(c Checkpoint) (string, error) {
	c.Expires = t.now().Add(tokenLifetime).Unix()
	body, err := json.Marshal(c)
	if err != nil {
		return "", err
	}
	mac := hmac.New(sha256.New, t.key)
	_, _ = mac.Write(body)
	return base64.RawURLEncoding.EncodeToString(body) + "." + base64.RawURLEncoding.EncodeToString(mac.Sum(nil)), nil
}
func (t *Tokens) Decode(value string, kind string, uid int64, convID uint64) (*Checkpoint, error) {
	if len(value) > maxTokenSize {
		return nil, ErrInvalidToken
	}
	parts := strings.Split(value, ".")
	if len(parts) != 2 {
		return nil, ErrInvalidToken
	}
	body, err := base64.RawURLEncoding.DecodeString(parts[0])
	if err != nil {
		return nil, ErrInvalidToken
	}
	signature, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return nil, ErrInvalidToken
	}
	mac := hmac.New(sha256.New, t.key)
	_, _ = mac.Write(body)
	if !hmac.Equal(signature, mac.Sum(nil)) {
		return nil, ErrInvalidToken
	}
	var c Checkpoint
	if json.Unmarshal(body, &c) != nil || c.Kind != kind || c.UID != uid || c.ConvID != convID || c.Expires <= t.now().Unix() {
		return nil, ErrInvalidToken
	}
	return &c, nil
}
