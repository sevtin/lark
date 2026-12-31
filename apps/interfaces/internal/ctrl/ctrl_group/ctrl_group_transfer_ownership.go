package ctrl_group

import (
	"lark/pkg/common/xgin"
	"lark/pkg/constant"
	pb "lark/pkg/proto/pb_group"
	"lark/pkg/xhttp"

	"github.com/gin-gonic/gin"
)

func (c *GroupCtrl) TransferOwnership(ctx *gin.Context) {
	req := new(pb.TransferOwnershipReq)
	if err := xgin.BindJSON(ctx, req); err != nil {
		return
	}
	req.Uid = ctx.GetInt64(constant.USER_UID)
	resp, err := c.client.TransferOwnership(ctx.Request.Context(), req)
	xhttp.WriteResponse(ctx, resp, nil, err)
}
