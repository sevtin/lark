package ctrl_user

import (
	"github.com/gin-gonic/gin"

	"lark/pkg/xhttp"

	"lark/pkg/constant"
	pb "lark/pkg/proto/pb_user"
)

func (c *UserCtrl) DeviceList(ctx *gin.Context) {
	req := new(pb.DeviceListReq)
	if err := bindRequest(ctx, req); err != nil {
		return
	}
	req.Uid = ctx.GetInt64(constant.USER_UID)
	req.SessionId = ctx.GetInt64(constant.USER_JWT_SESSION_ID)
	resp, err := c.userClient.DeviceList(ctx.Request.Context(), req)
	xhttp.WriteResponse(ctx, resp, resp.GetData(), err)
}
