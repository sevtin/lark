package ctrl_red

import (
	"github.com/gin-gonic/gin"
	"lark/pkg/common/xgin"
	"lark/pkg/constant"
	pb "lark/pkg/proto/pb_red"
	"lark/pkg/xhttp"
)

func (c *RedCtrl) SentList(ctx *gin.Context) {
	req := new(pb.SentListReq)
	if err := xgin.ShouldBindQuery(ctx, req); err != nil {
		return
	}
	req.Uid = ctx.GetInt64(constant.USER_UID)
	req.SessionId = ctx.GetInt64(constant.USER_JWT_SESSION_ID)
	resp, err := c.client.SentList(ctx.Request.Context(), req)
	xhttp.WriteResponse(ctx, resp, resp.GetData(), err)
}
