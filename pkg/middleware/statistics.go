package middleware

import (
	"context"
	"time"

	"github.com/gin-gonic/gin"
	"lark/pkg/common/xlog"
	"lark/pkg/common/xredis"
	"lark/pkg/constant"
)

const statisticsTimeout = 100 * time.Millisecond

// Statistics counts matched routes on a best-effort basis. Redis must not
// consume the entire request's latency budget when statistics are unavailable.
func Statistics(client *xredis.Client) gin.HandlerFunc {
	return func(ctx *gin.Context) {
		path := ctx.FullPath()
		// Unmatched routes have no route template; do not count them as an empty API.
		if path != "" {
			statsCtx, cancel := context.WithTimeout(ctx.Request.Context(), statisticsTimeout)
			_, err := client.WithContext(statsCtx).ZIncrBy(constant.RK_SYNC_API_REQUESTS, 1, path)
			cancel()
			if err != nil {
				xlog.Warn("API request statistics failed: ", err)
			}
		}
		ctx.Next()
	}
}
