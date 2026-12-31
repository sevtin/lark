package ctrl_msg

import (
	"github.com/gin-gonic/gin"

	"lark/pkg/common/xgin"
	"lark/pkg/constant"
	pb "lark/pkg/proto/pb_msg"
	"lark/pkg/xhttp"
)

func (c *MsgCtrl) Forward(ctx *gin.Context) {
	req := new(pb.ForwardReq)
	if err := xgin.BindJSON(ctx, req); err != nil {
		return
	}
	req.Uid = ctx.GetInt64(constant.USER_UID)
	req.SessionId = ctx.GetInt64(constant.USER_JWT_SESSION_ID)
	resp, err := c.client.Forward(ctx.Request.Context(), req)
	xhttp.WriteResponse(ctx, resp, resp.GetData(), err)
}
