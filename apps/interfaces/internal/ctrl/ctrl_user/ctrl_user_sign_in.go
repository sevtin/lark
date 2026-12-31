package ctrl_user

import (
	"github.com/gin-gonic/gin"

	"lark/pkg/xhttp"

	pb "lark/pkg/proto/pb_user"
)

func (c *UserCtrl) SignIn(ctx *gin.Context) {
	req := new(pb.SignInReq)
	if err := bindRequest(ctx, req); err != nil {
		return
	}
	req.ClientIp = ctx.ClientIP()
	resp, err := c.userClient.SignIn(ctx.Request.Context(), req)
	xhttp.WriteResponse(ctx, resp, resp.GetData(), err)
}
