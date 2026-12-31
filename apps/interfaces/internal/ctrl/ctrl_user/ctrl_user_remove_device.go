package ctrl_user

import (
	"github.com/gin-gonic/gin"

	"lark/pkg/xhttp"

	"lark/pkg/constant"
	pb "lark/pkg/proto/pb_user"
)

func (c *UserCtrl) RemoveDevice(ctx *gin.Context) {
	req := new(pb.RemoveDeviceReq)
	if err := bindRequest(ctx, req); err != nil {
		return
	}
	req.Uid = ctx.GetInt64(constant.USER_UID)
	resp, err := c.userClient.RemoveDevice(ctx.Request.Context(), req)
	xhttp.WriteResponse(ctx, resp, resp.GetData(), err)
}
