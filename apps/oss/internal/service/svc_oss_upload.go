package service

import (
	"bytes"
	"context"
	"fmt"
	"image"
	"image/gif"
	_ "image/jpeg"
	_ "image/png"
	"net/http"
	"path/filepath"
	"strings"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"lark/pkg/common/xlog"
	"lark/pkg/proto/pb_oss"
	"lark/pkg/xhttp"
)

const (
	// maxImageDimensionPixels 限制上传图片单边的像素数。
	maxImageDimensionPixels = 32_768
	// maxImageAreaHundredMillionPixels 是上传图片面积上限，以亿像素为单位。
	maxImageAreaHundredMillionPixels = 1
	// maxImageAreaPixels 限制上传图片的像素总数。
	maxImageAreaPixels = maxImageAreaHundredMillionPixels * 100_000_000
)

func (s *OSSService) upload(ctx context.Context, req *pb_oss.UploadReq, limit int, picture bool) (*pb_oss.UploadResp, error) {
	resp := &pb_oss.UploadResp{Msg: "success"}
	// 内部RPC仍防御性限制字节数；HTTP接入层负责请求字段绑定。
	content := req.GetContent()
	if len(content) == 0 || len(content) > limit {
		resp.Code, resp.Msg = xhttp.ERROR_CODE_HTTP_REQ_PARAM_ERR, "文件为空或超过大小限制"
		return resp, nil
	}
	mimeType := http.DetectContentType(content)
	var width, height int32
	fileName := filepath.Base(strings.ReplaceAll(req.GetFileName(), `\`, "/"))
	storageName := fileName
	if picture {
		dimensions, format, err := image.DecodeConfig(bytes.NewReader(content))
		if err != nil || dimensions.Width <= 0 || dimensions.Height <= 0 || dimensions.Width > maxImageDimensionPixels || dimensions.Height > maxImageDimensionPixels || int64(dimensions.Width)*int64(dimensions.Height) > maxImageAreaPixels {
			resp.Code, resp.Msg = xhttp.ERROR_CODE_HTTP_REQ_PARAM_ERR, fmt.Sprintf("仅支持有效的JPEG、PNG、GIF图片，最大%d亿像素、单边%d像素", maxImageAreaHundredMillionPixels, maxImageDimensionPixels)
			return resp, nil
		}
		// 图片头只证明格式与尺寸；完整解码后才发布，避免损坏正文或动画后续帧被当作上传成功。
		if format == "gif" {
			_, err = gif.DecodeAll(bytes.NewReader(content))
		} else {
			_, _, err = image.Decode(bytes.NewReader(content))
		}
		if err != nil {
			resp.Code, resp.Msg = xhttp.ERROR_CODE_HTTP_REQ_PARAM_ERR, "图片内容损坏或不完整"
			return resp, nil
		}
		width, height = int32(dimensions.Width), int32(dimensions.Height)
		// 图片扩展名由实际内容决定，忽略客户端声明的类型。
		mimeType = "image/" + format
		storageName = strings.TrimSuffix(fileName, filepath.Ext(fileName)) + "." + format
	}
	id, err := s.storage.Save(ctx, storageName, content)
	if err != nil {
		if ctx.Err() != nil {
			return nil, status.FromContextError(ctx.Err()).Err()
		}
		xlog.Errorf("save local upload: %v", err)
		return nil, status.Error(codes.Internal, "save local upload failed")
	}
	resp.Data = &pb_oss.UploadData{
		ResourceId: id,
		Url:        s.storage.URL(id),
		FileName:   fileName,
		SizeBytes:  int64(len(content)),
		MimeType:   mimeType,
		Width:      width,
		Height:     height,
	}
	return resp, nil
}
