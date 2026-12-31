package middleware

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strconv"
	"testing"
	"time"

	"github.com/gin-gonic/gin"

	"lark/pkg/common/xjwt"
	"lark/pkg/common/xredis"
	"lark/pkg/conf"
	"lark/pkg/constant"
)

func TestRedisMiddlewareInstances(t *testing.T) {
	addr := os.Getenv("XREDIS_TEST_ADDR")
	if addr == "" {
		t.Skip("set XREDIS_TEST_ADDR to an isolated Redis server")
	}
	type fixture struct {
		client *xredis.Client
		router *gin.Engine
		uid    int64
		token  string
	}
	var fixtures []fixture
	for _, uid := range []int64{101, 202} {
		client, err := xredis.NewClient(t.Context(), &conf.Redis{
			Address: []string{addr}, Single: true,
			Prefix: fmt.Sprintf("middleware-test:%d:%d:", time.Now().UnixNano(), uid),
		})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			_ = client.Del(constant.RK_SYNC_TOKEN_USER+"shared", constant.RK_SYNC_API_REQUESTS)
			_ = client.Close()
		})
		tokens, err := xjwt.NewWsTokenManager([]byte(fmt.Sprintf("%016d", uid)))
		if err != nil {
			t.Fatal(err)
		}
		grant, err := tokens.Issue(uid, 1)
		if err != nil {
			t.Fatal(err)
		}
		router := gin.New()
		router.Use(Statistics(client))
		respond := func(ctx *gin.Context) {
			ctx.String(http.StatusOK, "%v", ctx.MustGet(constant.USER_UID))
		}
		router.GET("/ws", WsAuth(tokens), respond)
		fixtures = append(fixtures, fixture{client: client, router: router, uid: uid, token: grant.Token})
	}
	// Independent AES keys authorize identities; statistics remain per Redis instance.
	for _, f := range fixtures {
		for _, path := range []string{"/ws?token=" + f.token} {
			request := httptest.NewRequest(http.MethodGet, path, nil)
			response := httptest.NewRecorder()
			f.router.ServeHTTP(response, request)
			if response.Code != http.StatusOK || response.Body.String() != strconv.FormatInt(f.uid, 10) {
				t.Fatalf("uid=%d path=%s: status=%d body=%s", f.uid, path, response.Code, response.Body.String())
			}
		}
		for _, path := range []string{"/ws"} {
			score, err := f.client.Raw().ZScore(t.Context(), f.client.RealKey(constant.RK_SYNC_API_REQUESTS), path).Result()
			if err != nil || score != 1 {
				t.Fatalf("uid=%d path=%s: count=%v err=%v", f.uid, path, score, err)
			}
		}
	}
}
