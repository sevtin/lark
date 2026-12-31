package service

import (
	"context"
	"errors"
	"gorm.io/gorm"
	"lark/apps/internal/funding/testutil"
	"lark/domain/cache"
	"lark/domain/po"
	"lark/domain/repo"
	pb "lark/pkg/proto/pb_user"
	"testing"
	"time"
)

type signupCodes struct{ cache.UserCodeCache }

func (signupCodes) Consume(context.Context, string, string, string, string) error { return nil }

type signupTokens struct{}

func (signupTokens) RefreshExpiry() int64 { return time.Now().Add(time.Hour).UnixMilli() }
func (signupTokens) Sign(int64, int64, uint64) (string, int64, error) {
	return "test-token", time.Now().Add(time.Minute).UnixMilli(), nil
}

type brokenSignupSecurity struct{ repo.WalletSecurityRepository }

func (brokenSignupSecurity) CreateTx(context.Context, *gorm.DB, *po.WalletSecurity) error {
	return errors.New("injected security insert failure")
}

type brokenSignupWallet struct{ repo.WalletRepository }

func (brokenSignupWallet) CreateTx(context.Context, *gorm.DB, *po.Wallet) error {
	return errors.New("injected wallet insert failure")
}

func TestIntegrationRegistrationWalletAtomicity(t *testing.T) {
	for _, failure := range []string{"", "wallet", "security"} {
		t.Run(failure, func(t *testing.T) {
			f := testutil.New(t, "schema_user.sql")
			s := &userService{db: f.DB, accountRepo: repo.NewUserAccountRepository(f.DB), profileRepo: repo.NewUserProfileRepository(f.DB), configRepo: repo.NewUserConfigRepository(f.DB), sessionRepo: repo.NewUserSessionRepository(f.DB), walletRepo: f.Wallets, walletSecurityRepo: f.Security, codeCache: signupCodes{}, sessionCache: cache.NewUserSessionCache(f.Redis), tokens: signupTokens{}, nowMillis: func() int64 { return time.Now().UnixMilli() }, newRefreshToken: func() (string, error) { return "test-refresh-token", nil }}
			if failure == "wallet" {
				s.walletRepo = brokenSignupWallet{}
			}
			if failure == "security" {
				s.walletSecurityRepo = brokenSignupSecurity{}
			}
			resp, err := s.SignUp(t.Context(), &pb.SignUpReq{CountryCode: "+86", Phone: "13000000001", Code: "123456", Password: "0123456789abcdef0123456789abcdef", Nickname: "test", DeviceId: "test", Platform: 1})
			if failure != "" {
				if err == nil {
					t.Fatal("injected failure accepted")
				}
				for _, table := range []string{"user_account", "user_profile", "user_config", "user_session", "wallet", "wallet_security"} {
					if f.Count(t, table) != 0 {
						t.Fatalf("%s survived registration rollback", table)
					}
				}
				return
			}
			if err != nil || resp.Code != 0 {
				t.Fatalf("registration: %v %v", resp, err)
			}
			w, err := f.Wallets.ByOwner(t.Context(), uint64(resp.Data.Uid), "CNY")
			if err != nil {
				t.Fatal(err)
			}
			security, err := f.Security.Get(t.Context(), uint64(resp.Data.Uid))
			if err != nil {
				t.Fatal(err)
			}
			if w.Balance != 0 || w.FrozenAmount != 0 || w.AssetType != 1 || security.PayPasswordHash != "" || security.PasswordVer != 0 || f.Count(t, "wallet_flow") != 0 {
				t.Fatal("incorrect initial wallet/security")
			}
		})
	}
}
