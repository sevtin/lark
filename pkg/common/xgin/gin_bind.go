package xgin

import (
	"github.com/gin-gonic/gin"

	"lark/pkg/xhttp"
)

// BindJSON writes an error response and aborts the handler chain on failure.
// The caller must return from its current handler when an error is returned.
func BindJSON(ctx *gin.Context, params interface{}) error {
	return bindError(ctx, ctx.ShouldBindWith(params, SonicJSON))
}

// BindJSONStrict rejects fields outside the request protocol.
func BindJSONStrict(ctx *gin.Context, params interface{}) error {
	return bindError(ctx, ctx.ShouldBindWith(params, SonicJSONStrict))
}

// ShouldBind binds request parameters with the same error handling as BindJSON.
// Unlike gin.Context.ShouldBind, this wrapper writes and aborts on failure.
func ShouldBind(ctx *gin.Context, params interface{}) error {
	return bindError(ctx, ctx.ShouldBind(params))
}

// ShouldBindQuery binds query parameters with the same error handling as BindJSON.
// Unlike gin.Context.ShouldBindQuery, this wrapper writes and aborts on failure.
func ShouldBindQuery(ctx *gin.Context, params interface{}) error {
	return bindError(ctx, ctx.ShouldBindQuery(params))
}

func bindError(ctx *gin.Context, err error) error {
	if err == nil {
		return nil
	}
	xhttp.AbortWithError(ctx, xhttp.ERROR_CODE_HTTP_REQ_PARAM_ERR, err.Error())
	return err
}
