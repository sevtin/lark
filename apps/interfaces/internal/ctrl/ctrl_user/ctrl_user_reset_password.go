package ctrl_user

import (
	"github.com/gin-gonic/gin"

	"lark/pkg/xhttp"

	pb "lark/pkg/proto/pb_user"
)

func (c *UserCtrl) ResetPassword(ctx *gin.Context) {
	req := new(pb.ResetPasswordReq)
	if err := bindRequest(ctx, req); err != nil {
		return
	}
	resp, err := c.userClient.ResetPassword(ctx.Request.Context(), req)
	xhttp.WriteResponse(ctx, resp, resp.GetData(), err)
}
