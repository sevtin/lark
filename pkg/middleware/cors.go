package middleware

import (
	"net/http"

	"github.com/gin-gonic/gin"
)

// Cors allows credential-free requests from any origin by default.
// Pass exact trusted origins to enable cross-origin cookies and credentials.
// A wildcard allows any origin but never enables credentials.
func Cors(allowedOrigins ...string) gin.HandlerFunc {
	origins := make(map[string]bool, len(allowedOrigins))
	wildcard := len(allowedOrigins) == 0
	for _, origin := range allowedOrigins {
		origins[origin] = true
		wildcard = wildcard || origin == "*"
	}
	return func(c *gin.Context) {
		// CORS headers also differ between requests with and without Origin.
		// Add preserves Vary values set by other middleware.
		c.Writer.Header().Add("Vary", "Origin")
		if c.Request.Method == http.MethodOptions {
			c.Writer.Header().Add("Vary", "Access-Control-Request-Method")
		}
		origin := c.GetHeader("Origin")
		if origin == "" {
			c.Next()
			return
		}
		// Browsers also send Origin on same-origin POST requests. These do not
		// require CORS permission, even when a cross-origin allowlist is configured.
		scheme := "http"
		if c.Request.TLS != nil {
			scheme = "https"
		}
		if origin == scheme+"://"+c.Request.Host {
			c.Next()
			return
		}
		if wildcard {
			c.Header("Access-Control-Allow-Origin", "*")
		} else if origins[origin] {
			c.Header("Access-Control-Allow-Origin", origin)
			c.Header("Access-Control-Allow-Credentials", "true")
		} else {
			c.AbortWithStatus(http.StatusForbidden)
			return
		}
		c.Header("Access-Control-Expose-Headers", "Content-Length, Content-Type")
		if c.Request.Method == http.MethodOptions && c.GetHeader("Access-Control-Request-Method") != "" {
			c.Header("Access-Control-Allow-Methods", "GET, HEAD, POST, PUT, PATCH, DELETE, OPTIONS")
			c.Header("Access-Control-Allow-Headers", "Origin, Content-Type, Content-Length, Accept-Encoding, X-CSRF-Token, Authorization, Accept, X-Requested-With")
			c.Header("Access-Control-Max-Age", "86400")
			c.AbortWithStatus(http.StatusNoContent)
			return
		}
		c.Next()
	}
}
