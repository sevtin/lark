package ctrl_user

import (
	"github.com/gin-gonic/gin"

	pb "lark/pkg/proto/pb_user"
	"lark/pkg/xhttp"
)

func (c *UserCtrl) AppConfig(ctx *gin.Context) {
	req := new(pb.AppConfigReq)
	if err := bindRequest(ctx, req); err != nil {
		return
	}
	ctx.Header("Cache-Control", "no-store")
	resp, err := c.userClient.AppConfig(ctx.Request.Context(), req)
	xhttp.WriteResponse(ctx, resp, resp.GetData(), err)
}
