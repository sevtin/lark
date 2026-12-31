package xredis

import (
	"context"
	"errors"
	"fmt"
	"os"
	"reflect"
	"testing"
	"time"

	"github.com/redis/go-redis/v9"

	"lark/pkg/conf"
)

// Run against isolated servers using XREDIS_TEST_ADDR and
// XREDIS_TEST_CLUSTER_ADDR. The deadline test briefly pauses these servers.
func TestRedisIntegration(t *testing.T) {
	for _, tc := range []struct {
		name   string
		env    string
		single bool
	}{
		{"single", "XREDIS_TEST_ADDR", true},
		{"cluster", "XREDIS_TEST_CLUSTER_ADDR", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			addr := os.Getenv(tc.env)
			if addr == "" {
				t.Skipf("set %s to an isolated Redis server", tc.env)
			}
			ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
			defer cancel()
			client, err := NewClient(ctx, &conf.Redis{
				Address: []string{addr}, Single: tc.single,
				Prefix: fmt.Sprintf("xredis-test:%d:", time.Now().UnixNano()),
			})
			if err != nil {
				t.Fatal(err)
			}
			defer client.Close()
			client = client.WithContext(ctx)
			if client.Single() != tc.single {
				t.Fatalf("Single()=%v, want %v", client.Single(), tc.single)
			}
			t.Run("independent clients", func(t *testing.T) {
				first, err := NewClient(ctx, &conf.Redis{Address: []string{addr}, Single: tc.single, Prefix: client.GetPrefix() + "first:"})
				if err != nil {
					t.Fatal(err)
				}
				defer first.Close()
				second, err := NewClient(ctx, &conf.Redis{Address: []string{addr}, Single: tc.single, Prefix: client.GetPrefix() + "second:"})
				if err != nil {
					t.Fatal(err)
				}
				defer second.Close()
				defer second.Del("shared")
				if err := first.Set("shared", "first", time.Minute); err != nil {
					t.Fatal(err)
				}
				if err := second.Set("shared", "second", time.Minute); err != nil {
					t.Fatal(err)
				}
				for _, entry := range []struct {
					client *Client
					want   string
				}{{first, "first"}, {second, "second"}} {
					got, err := entry.client.Get("shared")
					if err != nil || got != entry.want {
						t.Fatalf("Get=%q, err=%v, want %q", got, err, entry.want)
					}
				}
				if err := first.Del("shared"); err != nil {
					t.Fatal(err)
				}
				if err := first.Close(); err != nil {
					t.Fatal(err)
				}
				got, err := second.Get("shared")
				if err != nil || got != "second" {
					t.Fatalf("closing first client affected second: Get=%q, err=%v", got, err)
				}
			})
			keys := []string{"{a}", "{b}"}
			defer client.CUnlink(append(keys, "list", "ttl", "hash"))
			if err := client.CSet(keys, []interface{}{"a", "b"}, time.Minute); err != nil {
				t.Fatal(err)
			}
			if err := client.Del(keys...); err != nil {
				t.Fatalf("delete keys in different slots: %v", err)
			}
			for _, key := range keys {
				n, err := client.Raw().Exists(ctx, client.RealKey(key)).Result()
				if err != nil || n != 0 {
					t.Fatalf("key %q still exists: count=%d, err=%v", key, n, err)
				}
			}
			t.Run("batch commands", func(t *testing.T) {
				if err := client.CSets(keys, []interface{}{"a", "b"}, []time.Duration{time.Minute, time.Minute}); err != nil {
					t.Fatal(err)
				}
				got, err := client.CMGet(keys)
				if err != nil || !reflect.DeepEqual(got, []string{"a", "b"}) {
					t.Fatalf("CMGet=%v, err=%v", got, err)
				}
				if err := client.CUnlink(keys); err != nil {
					t.Fatal(err)
				}
				got, err = client.CMGet(keys)
				if err != nil || !reflect.DeepEqual(got, []string{"", ""}) {
					t.Fatalf("CMGet after unlink=%v, err=%v", got, err)
				}
				if err := client.CBatchHSet(keys, "field", []string{"a", "b"}); err != nil {
					t.Fatal(err)
				}
				for i, key := range keys {
					value, err := client.HGet(key, "field")
					if err != nil || value != []string{"a", "b"}[i] {
						t.Fatalf("HGet(%q)=%q, err=%v", key, value, err)
					}
				}
				if err := client.CHDel(keys, []string{"field", "field"}); err != nil {
					t.Fatal(err)
				}
				for _, key := range keys {
					exists, err := client.Raw().HExists(ctx, client.RealKey(key), "field").Result()
					if err != nil || exists {
						t.Fatalf("HExists(%q)=%v, err=%v", key, exists, err)
					}
				}
			})
			if _, err := client.LPush("list", "original"); err != nil {
				t.Fatal(err)
			}
			for _, value := range []interface{}{"replacement", int64(42)} {
				if _, err := client.LSet("list", 0, value); err != nil {
					t.Fatal(err)
				}
				got, err := client.LRange("list", 0, -1)
				if err != nil || !reflect.DeepEqual(got, []string{fmt.Sprint(value)}) {
					t.Fatalf("list=%v, err=%v, want [%v]", got, err, value)
				}
			}
			if value, err := client.RPop("list"); err != nil || value != "42" {
				t.Fatalf("RPop=%q, err=%v", value, err)
			}
			if _, err := client.RPop("list"); !errors.Is(err, redis.Nil) {
				t.Fatalf("empty RPop error=%v, want redis.Nil", err)
			}
			t.Run("keep ttl", func(t *testing.T) {
				if err := client.Set("ttl", "original", time.Minute); err != nil {
					t.Fatal(err)
				}
				if err := client.Set("ttl", "replacement", redis.KeepTTL); err != nil {
					t.Fatal(err)
				}
				ttl, err := client.Raw().PTTL(ctx, client.RealKey("ttl")).Result()
				if err != nil || ttl <= 0 || ttl > time.Minute {
					t.Fatalf("PTTL=%v, err=%v; expected preserved expiration", ttl, err)
				}
			})
			t.Run("hash expiration", func(t *testing.T) {
				if err := client.CHMSet("hash", map[string]interface{}{"field": "value"}, 1500*time.Millisecond); err != nil {
					t.Fatal(err)
				}
				ttl, err := client.Raw().PTTL(ctx, client.RealKey("hash")).Result()
				if err != nil || ttl <= time.Second || ttl > 1500*time.Millisecond {
					t.Fatalf("PTTL=%v, err=%v; expected millisecond expiration", ttl, err)
				}
			})
			t.Run("failed hash write preserves expiration", func(t *testing.T) {
				if err := client.Set("hash", "original", time.Minute); err != nil {
					t.Fatal(err)
				}
				err := client.CHMSet("hash", map[string]interface{}{"field": "value"}, 1500*time.Millisecond)
				if err == nil || !redis.HasErrorPrefix(err, "WRONGTYPE") {
					t.Fatalf("error=%v, want WRONGTYPE", err)
				}
				ttl, err := client.Raw().PTTL(ctx, client.RealKey("hash")).Result()
				if err != nil || ttl < 30*time.Second {
					t.Fatalf("failed hash write changed expiration: PTTL=%v, err=%v", ttl, err)
				}
			})
			t.Run("deadline during read", func(t *testing.T) {
				// Warm the route and connection before pausing Redis so the deadline
				// exercises an in-flight read rather than connection establishment.
				if _, err := client.Get("ttl"); err != nil {
					t.Fatal(err)
				}
				pause := func(node *redis.Client) error {
					return node.Do(ctx, "CLIENT", "PAUSE", 1000, "ALL").Err()
				}
				var err error
				if tc.single {
					err = pause(client.GetSingleClient())
				} else {
					err = client.GetClient().ForEachMaster(ctx, func(_ context.Context, node *redis.Client) error {
						return pause(node)
					})
				}
				if err != nil {
					t.Fatal(err)
				}
				deadlineCtx, cancel := context.WithTimeout(ctx, 50*time.Millisecond)
				defer cancel()
				_, err = client.WithContext(deadlineCtx).Get("ttl")
				if !errors.Is(err, context.DeadlineExceeded) && !os.IsTimeout(err) {
					t.Fatalf("Get error=%v; expected deadline or network timeout", err)
				}
			})
		})
	}
}

// ACL fixtures must disable the default user and enable the configured named user.
func TestRedisACLAuthentication(t *testing.T) {
	username := os.Getenv("XREDIS_ACL_TEST_USERNAME")
	password := os.Getenv("XREDIS_ACL_TEST_PASSWORD")
	if username == "" || password == "" {
		t.Skip("set XREDIS_ACL_TEST_USERNAME and XREDIS_ACL_TEST_PASSWORD")
	}
	for _, fixture := range []struct {
		name       string
		addressEnv string
		single     bool
	}{
		{"single", "XREDIS_ACL_TEST_ADDR", true},
		{"cluster", "XREDIS_ACL_TEST_CLUSTER_ADDR", false},
	} {
		t.Run(fixture.name, func(t *testing.T) {
			address := os.Getenv(fixture.addressEnv)
			if address == "" {
				t.Skipf("set %s to an isolated ACL-enabled Redis server", fixture.addressEnv)
			}
			cfg := conf.Redis{
				Address:  []string{address},
				Username: username,
				Password: password,
				Single:   fixture.single,
				Prefix:   fmt.Sprintf("xredis-acl:%d:", time.Now().UnixNano()),
			}
			client, err := NewClient(t.Context(), &cfg)
			if err != nil {
				t.Fatal(err)
			}
			defer client.Close()
			defer client.Del("auth-test")
			if err := client.Set("auth-test", "authenticated", time.Minute); err != nil {
				t.Fatal(err)
			}
			if got, err := client.Get("auth-test"); err != nil || got != "authenticated" {
				t.Fatalf("authenticated read failed: %q, %v", got, err)
			}
			for _, credentials := range []struct {
				name     string
				username string
				password string
			}{
				{"wrong password", username, password + "-invalid"},
				{"missing named user", "", password},
			} {
				t.Run(credentials.name, func(t *testing.T) {
					invalid := cfg
					invalid.Username = credentials.username
					invalid.Password = credentials.password
					ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
					defer cancel()
					rejected, err := NewClient(ctx, &invalid)
					if rejected != nil {
						_ = rejected.Close()
						t.Fatal("invalid Redis credentials returned a client")
					}
					if err == nil {
						t.Fatal("invalid Redis credentials were accepted")
					}
				})
			}
		})
	}
}
