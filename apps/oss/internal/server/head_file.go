package server

import (
	"github.com/gin-gonic/gin"

	"lark/apps/oss/internal/storage"
)

func headFile(local *storage.Local) gin.HandlerFunc {
	return func(ctx *gin.Context) {
		serveFile(ctx, local)
	}
}
