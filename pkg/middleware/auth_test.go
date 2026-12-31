package middleware

import (
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/bytedance/sonic"
	"github.com/gin-gonic/gin"

	"lark/pkg/common/xjwt"
	"lark/pkg/constant"
)

func authTokens(t *testing.T) *xjwt.TokenManager {
	t.Helper()
	tokens, err := xjwt.NewTokenManager(strings.Repeat("s", 32), "middleware-test", time.Minute, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	return tokens
}

func TestJwtAuthAuthorizationOnly(t *testing.T) {
	tokens := authTokens(t)
	router := gin.New()
	router.Match([]string{http.MethodGet, http.MethodPost}, "/api/user/config", JwtAuth(nil, tokens), func(ctx *gin.Context) {
		t.Error("invalid Authorization reached handler")
	})
	for _, header := range []string{"", "invalid", "Bearer", "Basic abc", "Bearer invalid", "Bearer a b"} {
		for _, method := range []string{http.MethodGet, http.MethodPost} {
			req := httptest.NewRequest(method, "/api/user/config?token=ignored", nil)
			req.AddCookie(&http.Cookie{Name: "jwt", Value: "ignored"})
			req.Header.Set("Authorization", header)
			response := httptest.NewRecorder()
			router.ServeHTTP(response, req)
			if code := responseCode(t, response); code != 401 {
				t.Fatalf("method=%s header=%q code=%d", method, header, code)
			}
		}
	}
}

func TestJwtAuthGetUsesSignedClaimsWithoutRedis(t *testing.T) {
	tokens := authTokens(t)
	const uid, sid int64 = 9007199254740993, 9007199254740995
	raw, _, err := tokens.Sign(uid, sid, 7)
	if err != nil {
		t.Fatal(err)
	}
	router := gin.New()
	router.GET("/", JwtAuth(nil, tokens), func(ctx *gin.Context) {
		if ctx.GetInt64(constant.USER_UID) != uid || ctx.GetInt64(constant.USER_JWT_SESSION_ID) != sid {
			t.Error("identity claims lost int64 precision")
		}
		ctx.Status(http.StatusNoContent)
	})
	req := httptest.NewRequest(http.MethodGet, "/?uid=1&session_id=2", nil)
	req.Header.Set("Authorization", "Bearer "+raw)
	response := httptest.NewRecorder()
	router.ServeHTTP(response, req)
	if response.Code != http.StatusNoContent {
		t.Fatalf("GET status=%d", response.Code)
	}
}

func TestJwtAuthRedisSession(t *testing.T) {
	client := middlewareRedis(t)
	tokens := authTokens(t)
	const uid, sid int64 = 9007199254740993, 9007199254740995
	raw, _, err := tokens.Sign(uid, sid, 7)
	if err != nil {
		t.Fatal(err)
	}
	key := xjwt.SessionStateKey(uid)
	field := strconv.FormatInt(sid, 10)
	t.Cleanup(func() { _ = client.Del(key) })
	future := time.Now().Add(time.Hour).UnixMilli()
	for _, tc := range []struct {
		name  string
		state any
		code  int32
	}{
		{"missing", nil, 401},
		{"malformed", "{", 401},
		{"expired", xjwt.SessionState{Version: 7, ExpiresTs: 1, Platform: 1}, 401},
		{"revoked version", xjwt.SessionState{Version: 6, ExpiresTs: future, Platform: 1}, 401},
		{"invalid platform", xjwt.SessionState{Version: 7, ExpiresTs: future, Platform: 0}, 401},
		{"valid", xjwt.SessionState{Version: 7, ExpiresTs: future, Platform: 1}, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if err := client.Del(key); err != nil {
				t.Fatal(err)
			}
			if tc.state != nil {
				state, ok := tc.state.(string)
				if !ok {
					state, err = sonic.MarshalString(tc.state)
					if err != nil {
						t.Fatal(err)
					}
				}
				if err := client.HSet(key, map[string]any{field: state}); err != nil {
					t.Fatal(err)
				}
			}
			for _, path := range []string{"/api/user/config", "/api/public"} {
				called := false
				router := gin.New()
				router.POST(path, JwtAuth(client, tokens), func(ctx *gin.Context) {
					called = true
					if ctx.GetInt64(constant.USER_UID) != uid || ctx.GetInt64(constant.USER_JWT_SESSION_ID) != sid {
						t.Error("identity lost int64 precision")
					}
					if platform, _ := ctx.Get(constant.USER_PLATFORM); platform != int32(1) {
						t.Error("POST platform did not come from the Redis session")
					}
					ctx.String(http.StatusOK, `{"code":0}`)
				})
				req := httptest.NewRequest(http.MethodPost, path, nil)
				req.Header.Set("Authorization", "bearer "+raw)
				response := httptest.NewRecorder()
				router.ServeHTTP(response, req)
				if code := responseCode(t, response); code != tc.code || called != (tc.code == 0) {
					t.Fatalf("path=%s code=%d called=%v", path, code, called)
				}
			}
		})
	}
	if err := client.Del(key); err != nil {
		t.Fatal(err)
	}
	if err := client.Close(); err != nil {
		t.Fatal(err)
	}
	router := gin.New()
	router.POST("/", JwtAuth(client, tokens), func(ctx *gin.Context) { t.Error("Redis failure allowed request") })
	req := httptest.NewRequest(http.MethodPost, "/", nil)
	req.Header.Set("Authorization", "Bearer "+raw)
	response := httptest.NewRecorder()
	router.ServeHTTP(response, req)
	if code := responseCode(t, response); code != 1709 {
		t.Fatalf("Redis failure code=%d", code)
	}
}
