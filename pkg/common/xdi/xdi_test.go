package xdi

import (
	"context"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"go.uber.org/fx"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
	"gorm.io/gorm"

	"lark/pkg/common/xjwt"
	"lark/pkg/common/xredis"
	"lark/pkg/conf"
)

type firstClient struct{ conn *grpc.ClientConn }
type secondClient struct{ conn *grpc.ClientConn }

func TestModulesComposeWithMultipleRPCClients(t *testing.T) {
	// Validate without opening connections: each typed RPC client has an independent
	// dependency, and the common resources can be consumed by any service module.
	err := fx.ValidateApp(
		Mysql(conf.Mysql{}),
		Redis(conf.Redis{}),
		Registry(conf.Etcd{}, "/test"),
		Tokens(conf.UserToken{}),
		RPCClient("first", func(conn *grpc.ClientConn) firstClient { return firstClient{conn} },
			grpc.WithTransportCredentials(insecure.NewCredentials())),
		RPCClient("second", func(conn *grpc.ClientConn) secondClient { return secondClient{conn} },
			grpc.WithTransportCredentials(insecure.NewCredentials())),
		fx.Invoke(func(*gorm.DB, *xredis.Client, *xjwt.TokenManager, firstClient, secondClient) {}),
		fx.NopLogger,
	)
	if err != nil {
		t.Fatal(err)
	}
}

func TestTokensUseApplicationConfiguration(t *testing.T) {
	cfg := conf.UserToken{
		Secret:     strings.Repeat("s", 32),
		Issuer:     "configured-issuer",
		AccessTTL:  time.Minute,
		RefreshTTL: time.Hour,
	}
	newManager := func(cfg conf.UserToken) *xjwt.TokenManager {
		t.Helper()
		var manager *xjwt.TokenManager
		app := fx.New(Tokens(cfg), fx.Populate(&manager), fx.NopLogger)
		if err := app.Err(); err != nil {
			t.Fatal(err)
		}
		return manager
	}

	signer := newManager(cfg)
	raw, _, err := signer.Sign(42, 7, 1)
	if err != nil {
		t.Fatal(err)
	}
	verifier := newManager(cfg)
	claims, err := verifier.Parse(raw)
	if err != nil || claims.Issuer != cfg.Issuer {
		t.Fatalf("configured verifier failed to validate token and issuer: %v", err)
	}

	cfg.Secret = strings.Repeat("x", 32)
	if _, err := newManager(cfg).Parse(raw); err == nil {
		t.Fatal("verifier accepted a token signed with a different secret")
	}
}

func TestRedisApplicationsOwnIndependentClients(t *testing.T) {
	address := os.Getenv("XREDIS_TEST_ADDR")
	if address == "" {
		t.Skip("set XREDIS_TEST_ADDR for the Redis lifecycle integration test")
	}
	create := func(prefix string) (*fx.App, *xredis.Client) {
		t.Helper()
		var client *xredis.Client
		app := fx.New(
			Redis(conf.Redis{Address: []string{address}, Single: true, Prefix: prefix}),
			fx.Populate(&client),
			fx.NopLogger,
		)
		if err := app.Err(); err != nil {
			t.Fatal(err)
		}
		ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
		defer cancel()
		if err := app.Start(ctx); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			if err := app.Stop(ctx); err != nil {
				t.Error(err)
			}
		})
		return app, client
	}
	prefix := fmt.Sprintf("xdi-test:%d:", time.Now().UnixNano())
	firstApp, first := create(prefix + "first:")
	_, second := create(prefix + "second:")
	if first == second {
		t.Fatal("Fx applications share a Redis singleton")
	}
	if err := first.Set("key", "first", time.Minute); err != nil {
		t.Fatal(err)
	}
	if err := second.Set("key", "second", time.Minute); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = second.Del("key") })
	if got, err := first.Get("key"); err != nil || got != "first" {
		t.Fatalf("client configuration was not isolated: %q, %v", got, err)
	}
	_ = first.Del("key")
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	if err := firstApp.Stop(ctx); err != nil {
		t.Fatal(err)
	}
	if err := first.Raw().Ping(ctx).Err(); err == nil || !strings.Contains(err.Error(), "closed") {
		t.Fatalf("first application's pool remained open: %v", err)
	}
	if err := second.Raw().Ping(ctx).Err(); err != nil {
		t.Fatalf("stopping first application closed another client's pool: %v", err)
	}
}

func TestNamedMysqlPoolsComposeWithoutReplacingDefault(t *testing.T) {
	type pools struct {
		fx.In
		Default  *gorm.DB
		Message  *gorm.DB `name:"message"`
		Sequence *gorm.DB `name:"sequence"`
	}
	err := fx.ValidateApp(
		Mysql(conf.Mysql{}),
		NamedMysql("message", conf.Mysql{}),
		NamedMysql("sequence", conf.Mysql{}),
		fx.Invoke(func(pools) {}),
		fx.NopLogger,
	)
	if err != nil {
		t.Fatal(err)
	}
	err = fx.ValidateApp(NamedMysql("message", conf.Mysql{}), fx.Invoke(func(*gorm.DB) {}), fx.NopLogger)
	if err == nil {
		t.Fatal("a named pool unexpectedly supplied the default database")
	}
}
