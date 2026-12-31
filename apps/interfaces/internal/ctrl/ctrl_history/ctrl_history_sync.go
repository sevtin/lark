package ctrl_history

import (
	"github.com/gin-gonic/gin"
	"lark/pkg/common/xgin"
	"lark/pkg/constant"
	pb "lark/pkg/proto/pb_history"
	"lark/pkg/xhttp"
)

func (c *HistoryCtrl) Sync(ctx *gin.Context) {
	req := new(pb.SyncReq)
	if err := xgin.ShouldBindQuery(ctx, req); err != nil {
		return
	}
	req.Uid = ctx.GetInt64(constant.USER_UID)
	resp, err := c.client.Sync(ctx.Request.Context(), req)
	xhttp.WriteResponse(ctx, resp, resp.GetData(), err)
}
