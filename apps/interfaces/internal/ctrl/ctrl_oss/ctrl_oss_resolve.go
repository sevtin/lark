package ctrl_oss

import (
	"github.com/gin-gonic/gin"

	"lark/pkg/common/xgin"
	"lark/pkg/proto/pb_oss"
	"lark/pkg/xhttp"
)

type resolveReq struct {
	ResourceID string `form:"resource_id" binding:"required,max=47"`
}

func (c *OSSCtrl) Resolve(ctx *gin.Context) {
	var params resolveReq
	if err := xgin.ShouldBindQuery(ctx, &params); err != nil {
		return
	}
	uid := xgin.GetUid(ctx)
	if uid == 0 {
		return
	}
	resp, err := c.client.Resolve(ctx.Request.Context(), &pb_oss.ResolveReq{Uid: uid, ResourceId: params.ResourceID})
	xhttp.WriteResponse(ctx, resp, resp.GetData(), err)
}
