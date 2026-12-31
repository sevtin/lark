package ctrl_friend

import (
	"github.com/gin-gonic/gin"
	"lark/pkg/common/xgin"
	"lark/pkg/constant"
	pb "lark/pkg/proto/pb_friend"
	"lark/pkg/xhttp"
)

func (c *FriendCtrl) OpenConversation(ctx *gin.Context) {
	req := new(pb.OpenConversationReq)
	if err := xgin.BindJSON(ctx, req); err != nil {
		return
	}
	req.Uid = ctx.GetInt64(constant.USER_UID)
	resp, err := c.client.OpenConversation(ctx.Request.Context(), req)
	xhttp.WriteResponse(ctx, resp, resp.GetData(), err)
}
