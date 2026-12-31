package xjwt

import (
	"encoding/base64"
	"github.com/bytedance/sonic"
	"testing"
	"time"
)

func TestWsTokenRoundTripAndNonceUniqueness(t *testing.T) {
	issuer, err := NewWsTokenManager([]byte("0123456789abcdef"))
	if err != nil {
		t.Fatal(err)
	}
	decryptor, _ := NewWsTokenManager([]byte("0123456789abcdef"))
	first, err := issuer.Issue(9007199254740993, 5)
	if err != nil {
		t.Fatal(err)
	}
	second, _ := issuer.Issue(first.Uid, 5)
	if first.Token == second.Token {
		t.Fatal("nonce reused")
	}
	identity, err := decryptor.Parse(first.Token)
	if err != nil || identity.Uid != first.Uid || identity.Platform != 5 {
		t.Fatalf("identity lost: %v", err)
	}
	if delta := identity.Expire - time.Now().Unix(); delta < 3599 || delta > 3600 {
		t.Fatalf("expiry %d", delta)
	}
}
func TestWsTokenRejectsForgeryWrongKeyAndInvalidClaims(t *testing.T) {
	manager, _ := NewWsTokenManager([]byte("0123456789abcdef"))
	other, _ := NewWsTokenManager([]byte("abcdef0123456789"))
	grant, _ := manager.Issue(42, 5)
	sealed, _ := base64.RawURLEncoding.DecodeString(grant.Token)
	sealed[len(sealed)-1] ^= 1
	for _, token := range []string{"", "broken", " ", base64.RawURLEncoding.EncodeToString(sealed)} {
		if _, err := manager.Parse(token); err == nil {
			t.Fatal("invalid token accepted")
		}
	}
	if _, err := other.Parse(grant.Token); err == nil {
		t.Fatal("wrong key accepted")
	}
	for _, claims := range []wsClaims{{UID: 42, Platform: 5, Expire: time.Now().Unix() - 1}, {UID: 0, Platform: 5, Expire: time.Now().Add(time.Hour).Unix()}, {UID: 42, Platform: 6, Expire: time.Now().Add(time.Hour).Unix()}} {
		payload, _ := sonic.Marshal(claims)
		nonce := make([]byte, manager.aead.NonceSize())
		token := base64.RawURLEncoding.EncodeToString(manager.aead.Seal(nonce, nonce, payload, []byte("chatly.ws.v1")))
		if _, err := manager.Parse(token); err == nil {
			t.Fatal("invalid claims accepted")
		}
	}
	for _, key := range [][]byte{nil, make([]byte, 15), make([]byte, 24), make([]byte, 32)} {
		if _, err := NewWsTokenManager(key); err == nil {
			t.Fatal("non-AES-128 key accepted")
		}
	}
}
