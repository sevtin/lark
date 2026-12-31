package middleware

import (
	"github.com/gin-gonic/gin"
	"lark/pkg/common/xjwt"
	"lark/pkg/constant"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestWsAuthDecryptsIdentityWithoutRedis(t *testing.T) {
	tokens, err := xjwt.NewWsTokenManager([]byte("0123456789abcdef"))
	if err != nil {
		t.Fatal(err)
	}
	grant, err := tokens.Issue(9007199254740993, 5)
	if err != nil {
		t.Fatal(err)
	}
	called := false
	router := gin.New()
	router.GET("/ws", WsAuth(tokens), func(c *gin.Context) {
		called = true
		if c.GetInt64(constant.USER_UID) != grant.Uid || c.MustGet(constant.USER_PLATFORM) != uint32(5) {
			t.Fatal("untrusted or imprecise identity")
		}
		c.Status(http.StatusNoContent)
	})
	for _, token := range []string{grant.Token, "invalid"} {
		called = false
		response := httptest.NewRecorder()
		router.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/ws?uid=1&platform=1&token="+token, nil))
		if called != (token == grant.Token) {
			t.Fatal("incorrect authentication result")
		}
	}
}
