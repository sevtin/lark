package ctrl_user

import (
	"github.com/gin-gonic/gin"

	"lark/pkg/xhttp"

	"lark/pkg/constant"
	pb "lark/pkg/proto/pb_user"
)

func (c *UserCtrl) UpdatePassword(ctx *gin.Context) {
	req := new(pb.UpdatePasswordReq)
	if err := bindRequest(ctx, req); err != nil {
		return
	}
	req.Uid = ctx.GetInt64(constant.USER_UID)
	resp, err := c.userClient.UpdatePassword(ctx.Request.Context(), req)
	xhttp.WriteResponse(ctx, resp, resp.GetData(), err)
}
