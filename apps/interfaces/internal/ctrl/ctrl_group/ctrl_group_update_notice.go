package ctrl_group

import (
	"lark/pkg/common/xgin"
	"lark/pkg/constant"
	pb "lark/pkg/proto/pb_group"
	"lark/pkg/xhttp"

	"github.com/gin-gonic/gin"
)

func (c *GroupCtrl) UpdateNotice(ctx *gin.Context) {
	req := new(pb.UpdateNoticeReq)
	if err := xgin.BindJSON(ctx, req); err != nil {
		return
	}
	req.Uid = ctx.GetInt64(constant.USER_UID)
	resp, err := c.client.UpdateNotice(ctx.Request.Context(), req)
	xhttp.WriteResponse(ctx, resp, resp.GetData(), err)
}
