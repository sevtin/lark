package ctrl_oss

import (
	"github.com/gin-gonic/gin"

	"lark/pkg/proto/pb_oss"
	"lark/pkg/xhttp"
)

func (c *OSSCtrl) UploadImage(ctx *gin.Context) {
	req := readUpload(ctx, pb_oss.MaxImageBytes)
	if req == nil {
		return
	}
	resp, err := c.client.UploadImage(ctx.Request.Context(), req, uploadCallOptions()...)
	xhttp.WriteResponse(ctx, resp, resp.GetData(), err)
}
