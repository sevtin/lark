package middleware

import (
	"github.com/gin-gonic/gin"
	"lark/pkg/common/xlog"
	"time"
)

func Logger() gin.HandlerFunc {
	return func(c *gin.Context) {
		startTime := time.Now()
		c.Next()
		latency := time.Since(startTime)
		if latency > 100*time.Millisecond {
			method := c.Request.Method
			// Query parameters can contain WebSocket tokens and other credentials.
			requestURI := c.Request.URL.EscapedPath()
			status := c.Writer.Status()
			clientIP := c.ClientIP()
			xlog.Info("latency:", latency, " | method:", method, " | requestURI:", requestURI, " | status:", status, " | clientIP:", clientIP)
		}
	}
}
