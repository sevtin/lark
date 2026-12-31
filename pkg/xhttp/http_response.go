package xhttp

import (
	"net/http"

	"github.com/bytedance/sonic"
	"github.com/gin-gonic/gin"
)

type Result struct {
	Msg  string `json:"msg"`
	Code int32  `json:"code"`
}

type Resp struct {
	Result
	Data interface{}
}

func Success(ctx *gin.Context, data ...interface{}) {
	if len(data) == 0 || data[0] == nil {
		WriteJSON(ctx, http.StatusOK, gin.H{
			"code": 0,
			"msg":  "success",
		})
		return
	}
	WriteJSON(ctx, http.StatusOK, gin.H{
		"code": 0,
		"msg":  "success",
		"data": data[0],
	})
}

func Error(ctx *gin.Context, code int32, err string) {
	WriteJSON(ctx, http.StatusOK, gin.H{
		"code": code,
		"msg":  err,
	})
}

func (r *Resp) SetResult(code int32, msg string) {
	r.Code = code
	r.Msg = msg
}

func AbortWithError(ctx *gin.Context, code int32, err string) {
	ctx.Abort()
	WriteJSON(ctx, http.StatusOK, gin.H{
		"code": code,
		"msg":  err,
	})
}

// WriteJSON serializes API output with Sonic regardless of Gin build tags.
func WriteJSON(ctx *gin.Context, status int, value any) {
	data, err := sonic.Marshal(value)
	if err != nil {
		ctx.AbortWithStatus(http.StatusInternalServerError)
		return
	}
	ctx.Data(status, "application/json; charset=utf-8", data)
}
