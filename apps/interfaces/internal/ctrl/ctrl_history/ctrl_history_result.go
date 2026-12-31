package ctrl_history

import (
	"github.com/gin-gonic/gin"
	"lark/pkg/common/xgin"
	"lark/pkg/constant"
	pb "lark/pkg/proto/pb_history"
	"lark/pkg/xhttp"
)

func (c *HistoryCtrl) Result(ctx *gin.Context) {
	req := new(pb.ResultReq)
	if err := xgin.ShouldBindQuery(ctx, req); err != nil {
		return
	}
	req.Uid = ctx.GetInt64(constant.USER_UID)
	resp, err := c.client.Result(ctx.Request.Context(), req)
	xhttp.WriteResponse(ctx, resp, resp.GetData(), err)
}
