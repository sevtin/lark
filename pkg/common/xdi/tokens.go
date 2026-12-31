package xdi

import (
	"go.uber.org/fx"

	"lark/pkg/common/xjwt"
	"lark/pkg/conf"
)

// Tokens provides the configured token signer/verifier without global state.
func Tokens(cfg conf.UserToken) fx.Option {
	return fx.Provide(func() (*xjwt.TokenManager, error) {
		return xjwt.NewTokenManager(cfg.Secret, cfg.Issuer, cfg.AccessTTL, cfg.RefreshTTL)
	})
}

// WsTokens provides the AES-128-GCM issuer/decryptor; the key must be 16 bytes.
func WsTokens(cfg conf.WsToken) fx.Option {
	return fx.Provide(func() (*xjwt.WsTokenManager, error) { return xjwt.NewWsTokenManager([]byte(cfg.Key)) })
}
