package xjwt

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"github.com/bytedance/sonic"
	pb "lark/pkg/proto/pb_user"
	"time"
)

// WsTokenManager encrypts connection identity independently of API JWT sessions.
// Wire format: base64url(nonce || AES-128-GCM(ciphertext, authentication tag)).
type WsTokenManager struct{ aead cipher.AEAD }

type wsClaims struct {
	UID      int64  `json:"uid,string"`
	Platform uint32 `json:"platform"`
	Expire   int64  `json:"expire"`
}

func NewWsTokenManager(key []byte) (*WsTokenManager, error) {
	if len(key) != 16 {
		return nil, errors.New("websocket AES-128-GCM key must contain exactly 16 bytes")
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	return &WsTokenManager{aead: aead}, nil
}

func (m *WsTokenManager) Issue(uid int64, platform uint32) (*pb.WsToken, error) {
	if uid <= 0 || platform < 1 || platform > 5 {
		return nil, errors.New("invalid websocket identity")
	}
	claims := wsClaims{UID: uid, Platform: platform, Expire: time.Now().Add(time.Hour).Unix()}
	payload, err := sonic.Marshal(claims)
	if err != nil {
		return nil, err
	}
	nonce := make([]byte, m.aead.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return nil, err
	}
	// The version marker is authenticated but never part of the secret key.
	sealed := m.aead.Seal(nonce, nonce, payload, []byte("chatly.ws.v1"))
	return &pb.WsToken{Token: base64.RawURLEncoding.EncodeToString(sealed), Uid: uid, Platform: platform, Expire: claims.Expire}, nil
}

func (m *WsTokenManager) Parse(token string) (*pb.WsToken, error) {
	if m == nil || len(token) == 0 || len(token) > 1024 {
		return nil, errors.New("invalid websocket credential")
	}
	sealed, err := base64.RawURLEncoding.DecodeString(token)
	if err != nil || len(sealed) < m.aead.NonceSize()+m.aead.Overhead() {
		return nil, errors.New("invalid websocket credential")
	}
	size := m.aead.NonceSize()
	payload, err := m.aead.Open(nil, sealed[:size], sealed[size:], []byte("chatly.ws.v1"))
	if err != nil {
		return nil, errors.New("invalid websocket credential")
	}
	var claims wsClaims
	if err := sonic.Unmarshal(payload, &claims); err != nil {
		return nil, errors.New("invalid websocket credential")
	}
	if claims.UID <= 0 || claims.Platform < 1 || claims.Platform > 5 || claims.Expire <= time.Now().Unix() {
		return nil, errors.New("expired or invalid websocket identity")
	}
	return &pb.WsToken{Uid: claims.UID, Platform: claims.Platform, Expire: claims.Expire}, nil
}
