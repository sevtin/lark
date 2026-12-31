package ctrl_friend

import (
	"lark/pkg/common/xgin"
	"lark/pkg/constant"
	pb "lark/pkg/proto/pb_friend"
	"lark/pkg/xhttp"

	"github.com/gin-gonic/gin"
)

func (c *FriendCtrl) UpdateRemark(ctx *gin.Context) {
	req := new(pb.UpdateRemarkReq)
	if err := xgin.BindJSON(ctx, req); err != nil {
		return
	}
	req.Uid = ctx.GetInt64(constant.USER_UID)
	resp, err := c.client.UpdateRemark(ctx.Request.Context(), req)
	xhttp.WriteResponse(ctx, resp, nil, err)
}
