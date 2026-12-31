package xhttp

import (
	"github.com/gin-gonic/gin"

	"lark/pkg/common/xlog"
)

type RPCResult interface {
	GetCode() int32
	GetMsg() string
}

// WriteResponse converts an RPC result into the shared HTTP response format.
func WriteResponse(ctx *gin.Context, result RPCResult, data any, err error) {
	if err == nil {
		if result.GetCode() != 0 {
			Error(ctx, result.GetCode(), result.GetMsg())
			return
		}
		Success(ctx, data)
		return
	}
	xlog.Errorf("RPC failed: %v", err)
	Error(ctx, ERROR_CODE_HTTP_SERVICE_FAILURE, "service unavailable")
}
