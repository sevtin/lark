package ctrl_user

import (
	"github.com/gin-gonic/gin"

	"lark/pkg/xhttp"

	pb "lark/pkg/proto/pb_user"
)

func (c *UserCtrl) SignUp(ctx *gin.Context) {
	req := new(pb.SignUpReq)
	if err := bindRequest(ctx, req); err != nil {
		return
	}
	req.ClientIp = ctx.ClientIP()
	resp, err := c.userClient.SignUp(ctx.Request.Context(), req)
	xhttp.WriteResponse(ctx, resp, resp.GetData(), err)
}
