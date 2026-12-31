package xgin

import (
	"github.com/gin-gonic/gin"

	"lark/pkg/constant"
	"lark/pkg/xhttp"
)

// GetUid writes an error response and aborts the handler chain for an invalid UID.
// The caller must return from its current handler when zero is returned.
func GetUid(ctx *gin.Context) int64 {
	value, _ := ctx.Get(constant.USER_UID)
	uid, err := parseInteger(value, 64)
	if err != nil || uid <= 0 {
		xhttp.AbortWithError(ctx, xhttp.ERROR_CODE_HTTP_USER_ID_DOESNOT_EXIST, xhttp.ERROR_HTTP_USER_ID_DOESNOT_EXIST)
		return 0
	}
	return uid
}
