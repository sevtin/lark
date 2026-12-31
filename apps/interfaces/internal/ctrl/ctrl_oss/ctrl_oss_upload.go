package ctrl_oss

import (
	"io"
	"mime/multipart"
	"net/http"

	"github.com/gin-gonic/gin"
	"google.golang.org/grpc"

	"lark/pkg/common/xgin"
	"lark/pkg/proto/pb_oss"
	"lark/pkg/xhttp"
)

const (
	uploadFormMemoryBytes   = 1 << 20
	uploadFormOverheadBytes = 1 << 20
	uploadFilenameMaxBytes  = 255
)

type uploadReq struct {
	File *multipart.FileHeader `form:"file" binding:"required"`
}

func readUpload(ctx *gin.Context, limit int) *pb_oss.UploadReq {
	ctx.Request.Body = http.MaxBytesReader(ctx.Writer, ctx.Request.Body, int64(limit)+uploadFormOverheadBytes)
	// 仅保留1MiB表单内存；解析失败时也清理已创建的临时文件。
	err := ctx.Request.ParseMultipartForm(uploadFormMemoryBytes)
	if ctx.Request.MultipartForm != nil {
		defer ctx.Request.MultipartForm.RemoveAll()
	}
	if err != nil {
		xhttp.Error(ctx, xhttp.ERROR_CODE_HTTP_REQ_PARAM_ERR, "上传请求无效或超过大小限制")
		return nil
	}
	var params uploadReq
	if err := xgin.ShouldBind(ctx, &params); err != nil {
		return nil
	}
	if len(ctx.Request.MultipartForm.File["file"]) != 1 || len(ctx.Request.MultipartForm.File) != 1 || params.File.Size <= 0 || params.File.Size > int64(limit) || len(params.File.Filename) > uploadFilenameMaxBytes {
		xhttp.Error(ctx, xhttp.ERROR_CODE_HTTP_REQ_PARAM_ERR, "每次上传一个非空文件，文件名最长255字节，文件大小不能超过限制")
		return nil
	}
	uid := xgin.GetUid(ctx)
	if uid == 0 {
		return nil
	}
	file, err := params.File.Open()
	if err != nil {
		xhttp.Error(ctx, xhttp.ERROR_CODE_HTTP_OPEN_UPLOAD_FILE_FAILED, "打开上传文件失败")
		return nil
	}
	defer file.Close()
	content, err := io.ReadAll(io.LimitReader(file, int64(limit)+1))
	if err != nil || len(content) > limit {
		xhttp.Error(ctx, xhttp.ERROR_CODE_HTTP_READ_UPLOAD_FILE_FAILED, "读取上传文件失败")
		return nil
	}
	return &pb_oss.UploadReq{Uid: uid, FileName: params.File.Filename, Content: content}
}

// uploadCallOptions放宽大文件发送限制，与OSS的接收限制保持一致。
func uploadCallOptions() []grpc.CallOption {
	return []grpc.CallOption{grpc.MaxCallSendMsgSize(pb_oss.MaxRPCBytes)}
}
