package ctrl_friend

import (
	"lark/pkg/common/xgin"
	"lark/pkg/constant"
	pb "lark/pkg/proto/pb_friend"
	"lark/pkg/xhttp"

	"github.com/gin-gonic/gin"
)

func (c *FriendCtrl) Relation(ctx *gin.Context) {
	req := new(pb.RelationReq)
	if err := xgin.ShouldBindQuery(ctx, req); err != nil {
		return
	}
	req.Uid = ctx.GetInt64(constant.USER_UID)
	resp, err := c.client.Relation(ctx.Request.Context(), req)
	xhttp.WriteResponse(ctx, resp, resp.GetData(), err)
}
