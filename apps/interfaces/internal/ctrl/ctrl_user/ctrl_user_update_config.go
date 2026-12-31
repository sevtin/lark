package ctrl_user

import (
	"github.com/gin-gonic/gin"

	"lark/pkg/xhttp"

	"lark/pkg/constant"
	pb "lark/pkg/proto/pb_user"
)

func (c *UserCtrl) UpdateConfig(ctx *gin.Context) {
	req := new(pb.UpdateConfigReq)
	if err := bindRequest(ctx, req); err != nil {
		return
	}
	req.Uid = ctx.GetInt64(constant.USER_UID)
	resp, err := c.userClient.UpdateConfig(ctx.Request.Context(), req)
	xhttp.WriteResponse(ctx, resp, resp.GetData(), err)
}
