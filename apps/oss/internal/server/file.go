package server

import (
	"errors"
	"io"
	"mime"
	"net/http"

	"github.com/gin-gonic/gin"

	"lark/apps/oss/internal/storage"
)

func serveFile(ctx *gin.Context, local *storage.Local) {
	file, err := local.Open(ctx.Param("resource_id"))
	if err != nil {
		ctx.Status(http.StatusNotFound)
		return
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil || !info.Mode().IsRegular() {
		ctx.Status(http.StatusNotFound)
		return
	}
	var header [512]byte
	n, err := file.Read(header[:])
	if err != nil && !errors.Is(err, io.EOF) {
		ctx.Status(http.StatusInternalServerError)
		return
	}
	if _, err := file.Seek(0, io.SeekStart); err != nil {
		ctx.Status(http.StatusInternalServerError)
		return
	}
	contentType := http.DetectContentType(header[:n])
	ctx.Header("X-Content-Type-Options", "nosniff")
	ctx.Header("Content-Type", contentType)
	if contentType != "image/jpeg" && contentType != "image/png" && contentType != "image/gif" {
		ctx.Header("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": info.Name()}))
		ctx.Header("Content-Security-Policy", "sandbox")
	}
	http.ServeContent(ctx.Writer, ctx.Request, info.Name(), info.ModTime(), file)
}
