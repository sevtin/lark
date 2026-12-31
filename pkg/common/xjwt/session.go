package xjwt

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"math/big"
	"strconv"
	"time"

	"github.com/golang-jwt/jwt/v5"
)

const maxAccessTokenLength = 4096

var ErrToken = errors.New("invalid or expired token")

type Claims struct {
	UID       int64  `json:"sub,string"`
	SessionID int64  `json:"sid,string"`
	Version   uint64 `json:"ver,string"`
	Expires   int64  `json:"exp"`
	Issuer    string `json:"iss"`
}

type accessClaims struct {
	jwt.RegisteredClaims
	SessionID int64  `json:"sid,string"`
	Version   uint64 `json:"ver,string"`
}

type TokenManager struct {
	secret                []byte
	issuer                string
	accessTTL, refreshTTL time.Duration
}

func NewTokenManager(secret, issuer string, access, refresh time.Duration) (*TokenManager, error) {
	if len(secret) < 32 || issuer == "" || access < time.Second || refresh <= access {
		return nil, errors.New("token secret must contain at least 32 bytes; issuer and valid token lifetimes are required")
	}
	return &TokenManager{[]byte(secret), issuer, access, refresh}, nil
}

func (m *TokenManager) RefreshExpiry() int64 { return time.Now().Add(m.refreshTTL).UnixMilli() }

func (m *TokenManager) Sign(uid, sid int64, version uint64) (string, int64, error) {
	expires := jwt.NewNumericDate(time.Now().Add(m.accessTTL))
	claims := accessClaims{
		RegisteredClaims: jwt.RegisteredClaims{
			Subject:   strconv.FormatInt(uid, 10),
			Issuer:    m.issuer,
			ExpiresAt: expires,
		},
		SessionID: sid,
		Version:   version,
	}
	raw, err := jwt.NewWithClaims(jwt.SigningMethodHS256, claims).SignedString(m.secret)
	if err != nil {
		return "", 0, err
	}
	return raw, expires.UnixMilli(), nil
}

func (m *TokenManager) Parse(raw string) (*Claims, error) {
	if len(raw) > maxAccessTokenLength {
		return nil, ErrToken
	}
	var claims accessClaims
	token, err := jwt.ParseWithClaims(raw, &claims, func(*jwt.Token) (any, error) {
		return m.secret, nil
	},
		jwt.WithValidMethods([]string{jwt.SigningMethodHS256.Alg()}),
		jwt.WithIssuer(m.issuer),
		jwt.WithExpirationRequired(),
		jwt.WithStrictDecoding(),
	)
	if err != nil || !token.Valid || token.Header[jwt.HeaderType] != "JWT" {
		return nil, ErrToken
	}
	uid, err := strconv.ParseInt(claims.Subject, 10, 64)
	if err != nil || uid <= 0 || claims.SessionID <= 0 || claims.Version == 0 {
		return nil, ErrToken
	}
	return &Claims{
		UID:       uid,
		SessionID: claims.SessionID,
		Version:   claims.Version,
		Expires:   claims.ExpiresAt.Unix(),
		Issuer:    claims.Issuer,
	}, nil
}

func RandomToken() (string, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}

func Hash(raw string) string {
	sum := sha256.Sum256([]byte(raw))
	return hex.EncodeToString(sum[:])
}

// Code returns an unbiased, cryptographically random six-digit verification code.
func Code() (string, error) {
	value, err := rand.Int(rand.Reader, big.NewInt(900000))
	if err != nil {
		return "", err
	}
	value.Add(value, big.NewInt(100000))
	return value.String(), nil
}
