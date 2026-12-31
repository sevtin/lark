package middleware

import (
	"github.com/gin-gonic/gin"
	"lark/pkg/common/xjwt"
	"lark/pkg/constant"
	"lark/pkg/xhttp"
)

// WsAuth decrypts a one-hour AES-128-GCM identity; it does not read Redis.
func WsAuth(tokens *xjwt.WsTokenManager) gin.HandlerFunc {
	return func(ctx *gin.Context) {
		identity, err := tokens.Parse(ctx.Query("token"))
		if err != nil {
			xhttp.AbortWithError(ctx, xhttp.ERROR_CODE_HTTP_TOKEN_ERR, xhttp.ERROR_HTTP_TOKEN_ERR)
			return
		}
		ctx.Set(constant.USER_UID, identity.Uid)
		ctx.Set(constant.USER_PLATFORM, identity.Platform)
		ctx.Next()
	}
}
