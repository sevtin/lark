package middleware

import (
	"context"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/bytedance/sonic"
	"github.com/gin-gonic/gin"

	"lark/pkg/common/xjwt"
	"lark/pkg/common/xredis"
	"lark/pkg/constant"
	"lark/pkg/xhttp"
)

// JwtAuth verifies bearer tokens and checks the Redis session for non-GET requests.
func JwtAuth(client *xredis.Client, tokens *xjwt.TokenManager) gin.HandlerFunc {
	return func(ctx *gin.Context) {
		parts := strings.Fields(ctx.GetHeader("Authorization"))
		if len(parts) != 2 || !strings.EqualFold(parts[0], "Bearer") || len(parts[1]) > 4096 {
			xhttp.AbortWithError(ctx, xhttp.ERROR_CODE_HTTP_UNAUTHORIZED, "Bearer token required")
			return
		}
		claims, err := tokens.Parse(parts[1])
		if err != nil {
			xhttp.AbortWithError(ctx, xhttp.ERROR_CODE_HTTP_UNAUTHORIZED, "invalid credentials or expired session")
			return
		}
		if ctx.Request.Method != http.MethodGet {
			authCtx, cancel := context.WithTimeout(ctx.Request.Context(), 5*time.Second)
			raw, err := client.WithContext(authCtx).HGet(xjwt.SessionStateKey(claims.UID), strconv.FormatInt(claims.SessionID, 10))
			cancel()
			if err != nil {
				xhttp.AbortWithError(ctx, xhttp.ERROR_CODE_HTTP_SERVICE_FAILURE, "authentication service unavailable")
				return
			}
			var state xjwt.SessionState
			if raw == "" || sonic.UnmarshalString(raw, &state) != nil ||
				state.Version != claims.Version || state.ExpiresTs <= time.Now().UnixMilli() ||
				state.Platform == 0 || state.Platform > 5 {
				xhttp.AbortWithError(ctx, xhttp.ERROR_CODE_HTTP_UNAUTHORIZED, "invalid credentials or expired session")
				return
			}
			ctx.Set(constant.USER_PLATFORM, int32(state.Platform))
		}
		ctx.Set(constant.USER_UID, claims.UID)
		ctx.Set(constant.USER_JWT_SESSION_ID, claims.SessionID)
		ctx.Next()
	}
}
