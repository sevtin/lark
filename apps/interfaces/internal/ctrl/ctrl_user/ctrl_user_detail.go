package ctrl_user

import (
	"github.com/gin-gonic/gin"

	"lark/pkg/xhttp"

	"lark/pkg/constant"
	pb "lark/pkg/proto/pb_user"
)

type DetailReq struct {
	TargetUid int64 `form:"target_uid" binding:"omitempty,min=1"`
}

func (c *UserCtrl) Detail(ctx *gin.Context) {
	req := new(DetailReq)
	if err := bindRequest(ctx, req); err != nil {
		return
	}
	resp, err := c.userClient.Detail(ctx.Request.Context(), &pb.DetailReq{
		Uid:       ctx.GetInt64(constant.USER_UID),
		TargetUid: req.TargetUid,
	})
	xhttp.WriteResponse(ctx, resp, resp.GetData(), err)
}
