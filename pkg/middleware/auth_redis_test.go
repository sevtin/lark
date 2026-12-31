package middleware

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/redis/go-redis/v9"

	"lark/pkg/common/xredis"
	"lark/pkg/conf"
)

type stalledStatisticsHook struct{ t *testing.T }

func (h stalledStatisticsHook) DialHook(next redis.DialHook) redis.DialHook { return next }
func (h stalledStatisticsHook) ProcessPipelineHook(next redis.ProcessPipelineHook) redis.ProcessPipelineHook {
	return next
}
func (h stalledStatisticsHook) ProcessHook(next redis.ProcessHook) redis.ProcessHook {
	return func(ctx context.Context, cmd redis.Cmder) error {
		if cmd.Name() != "zincrby" {
			return next(ctx, cmd)
		}
		deadline, ok := ctx.Deadline()
		if !ok || time.Until(deadline) > statisticsTimeout {
			h.t.Error("statistics command has no bounded deadline")
			return context.DeadlineExceeded
		}
		<-ctx.Done()
		return ctx.Err()
	}
}

func middlewareRedis(t *testing.T) *xredis.Client {
	t.Helper()
	addr := os.Getenv("XREDIS_TEST_ADDR")
	if addr == "" {
		t.Skip("set XREDIS_TEST_ADDR to an isolated Redis server")
	}
	client, err := xredis.NewClient(t.Context(), &conf.Redis{Address: []string{addr}, Single: true, Prefix: fmt.Sprintf("middleware-regression:%d:", time.Now().UnixNano())})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = client.Close() })
	return client
}

func TestRedisMiddlewareFailure(t *testing.T) {
	client := middlewareRedis(t)
	if err := client.Close(); err != nil {
		t.Fatal(err)
	}
	router := gin.New()
	router.Use(Statistics(client))
	router.GET("/stats", func(c *gin.Context) { c.Status(204) })
	response := httptest.NewRecorder()
	router.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/stats", nil))
	if response.Code != 204 {
		t.Fatal("statistics failure blocked handler", response.Code)
	}
}

func TestStatisticsSlowRedis(t *testing.T) {
	client := middlewareRedis(t)
	client.Raw().AddHook(stalledStatisticsHook{t})
	router := gin.New()
	router.Use(Statistics(client))
	called := false
	router.GET("/stats", func(c *gin.Context) {
		called = true
		c.Status(http.StatusNoContent)
	})
	response := httptest.NewRecorder()
	start := time.Now()
	router.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/stats", nil))
	if !called || response.Code != http.StatusNoContent {
		t.Fatal("stalled statistics blocked request handler")
	}
	if elapsed := time.Since(start); elapsed > time.Second {
		t.Fatalf("statistics timeout was not enforced: %s", elapsed)
	}
}
