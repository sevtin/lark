package xgin

import (
	"github.com/gin-gonic/gin"

	"lark/pkg/constant"
	"lark/pkg/xhttp"
)

// GetPlatform writes an error response and aborts the handler chain for an invalid platform.
// The caller must return from its current handler when zero is returned.
func GetPlatform(ctx *gin.Context) int32 {
	value, _ := ctx.Get(constant.USER_PLATFORM)
	platform, err := parseInteger(value, 32)
	if err != nil || platform <= 0 {
		xhttp.AbortWithError(ctx, xhttp.ERROR_CODE_HTTP_PLATFORM_DOESNOT_EXIST, xhttp.ERROR_HTTP_PLATFORM_DOESNOT_EXIST)
		return 0
	}
	return int32(platform)
}
