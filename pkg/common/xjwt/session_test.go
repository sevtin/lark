package xjwt

import (
	"encoding/base64"
	"strings"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"
)

func TestSessionTokenPrecisionAndTampering(t *testing.T) {
	manager, err := NewTokenManager(strings.Repeat("s", 32), "test-user", time.Minute, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	const uid int64 = 9007199254740993
	const version uint64 = 9007199254740995
	raw, expires, err := manager.Sign(uid, uid+1, version)
	if err != nil {
		t.Fatal(err)
	}
	claims, err := manager.Parse(raw)
	if err != nil || claims.UID != uid || claims.SessionID != uid+1 || claims.Version != version || claims.Expires*1000 != expires {
		t.Fatalf("claims lost precision: %+v, %v", claims, err)
	}
	parts := strings.Split(raw, ".")
	parts[1] = base64.RawURLEncoding.EncodeToString([]byte(`{"sub":"1"}`))
	if _, err := manager.Parse(strings.Join(parts, ".")); err == nil {
		t.Fatal("tampered token accepted")
	}
}

func TestSessionTokenRejectsInvalidClaimsAndAlgorithms(t *testing.T) {
	manager, err := NewTokenManager(strings.Repeat("s", 32), "test-user", time.Minute, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct {
		name   string
		change func(*jwt.Token, *accessClaims)
	}{
		{"expired", func(_ *jwt.Token, c *accessClaims) { c.ExpiresAt = jwt.NewNumericDate(time.Now().Add(-time.Minute)) }},
		{"missing expiration", func(_ *jwt.Token, c *accessClaims) { c.ExpiresAt = nil }},
		{"wrong issuer", func(_ *jwt.Token, c *accessClaims) { c.Issuer = "other" }},
		{"invalid subject", func(_ *jwt.Token, c *accessClaims) { c.Subject = "invalid" }},
		{"missing session", func(_ *jwt.Token, c *accessClaims) { c.SessionID = 0 }},
		{"invalid version", func(_ *jwt.Token, c *accessClaims) { c.Version = 0 }},
		{"wrong algorithm", func(token *jwt.Token, _ *accessClaims) {
			token.Method = jwt.SigningMethodHS512
			token.Header[jwt.HeaderAlgorithm] = token.Method.Alg()
		}},
	} {
		t.Run(test.name, func(t *testing.T) {
			claims := accessClaims{
				RegisteredClaims: jwt.RegisteredClaims{
					Subject:   "42",
					Issuer:    manager.issuer,
					ExpiresAt: jwt.NewNumericDate(time.Now().Add(time.Minute)),
				},
				SessionID: 1,
				Version:   1,
			}
			token := jwt.NewWithClaims(jwt.SigningMethodHS256, &claims)
			test.change(token, &claims)
			raw, err := token.SignedString(manager.secret)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := manager.Parse(raw); err != ErrToken {
				t.Fatalf("Parse() error = %v, want %v", err, ErrToken)
			}
		})
	}
}

func TestRefreshTokenAndCode(t *testing.T) {
	first, err := RandomToken()
	if err != nil {
		t.Fatal(err)
	}
	second, err := RandomToken()
	if err != nil || first == second || len(first) != 43 || len(Hash(first)) != 64 {
		t.Fatal("refresh tokens must be distinct and contain 256 bits of entropy")
	}
	for i := 0; i < 20; i++ {
		code, err := Code()
		if err != nil || len(code) != 6 || code < "100000" || code > "999999" {
			t.Fatalf("invalid verification code: %q, %v", code, err)
		}
	}
}
