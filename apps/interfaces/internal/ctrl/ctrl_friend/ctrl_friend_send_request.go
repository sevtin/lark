package ctrl_friend

import (
	"lark/pkg/common/xgin"
	"lark/pkg/constant"
	pb "lark/pkg/proto/pb_friend"
	"lark/pkg/xhttp"

	"github.com/gin-gonic/gin"
)

func (c *FriendCtrl) SendRequest(ctx *gin.Context) {
	req := new(pb.SendRequestReq)
	if err := xgin.BindJSON(ctx, req); err != nil {
		return
	}
	req.Uid = ctx.GetInt64(constant.USER_UID)
	resp, err := c.client.SendRequest(ctx.Request.Context(), req)
	xhttp.WriteResponse(ctx, resp, resp.GetData(), err)
}
