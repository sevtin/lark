package ctrl_friend

import (
	"lark/pkg/common/xgin"
	"lark/pkg/constant"
	pb "lark/pkg/proto/pb_friend"
	"lark/pkg/xhttp"

	"github.com/gin-gonic/gin"
)

func (c *FriendCtrl) RejectRequest(ctx *gin.Context) {
	req := new(pb.RejectRequestReq)
	if err := xgin.BindJSON(ctx, req); err != nil {
		return
	}
	req.Uid = ctx.GetInt64(constant.USER_UID)
	resp, err := c.client.RejectRequest(ctx.Request.Context(), req)
	xhttp.WriteResponse(ctx, resp, nil, err)
}
