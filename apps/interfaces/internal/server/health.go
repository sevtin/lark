package server

import (
	"net/http"

	"github.com/gin-gonic/gin"
)

func health(ctx *gin.Context) {
	ctx.Status(http.StatusOK)
}
