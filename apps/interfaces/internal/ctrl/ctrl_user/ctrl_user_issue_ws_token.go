package ctrl_user

import (
	"github.com/gin-gonic/gin"
	"lark/pkg/constant"
	pb "lark/pkg/proto/pb_user"
	"lark/pkg/xhttp"
)

func (c *UserCtrl) IssueWsToken(ctx *gin.Context) {
	req := new(pb.IssueWsTokenReq)
	if err := bindRequest(ctx, req); err != nil {
		return
	}
	req.Uid = ctx.GetInt64(constant.USER_UID)
	platform, _ := ctx.Get(constant.USER_PLATFORM)
	trustedPlatform, _ := platform.(int32)
	req.Platform = uint32(trustedPlatform)
	resp, err := c.userClient.IssueWsToken(ctx.Request.Context(), req)
	xhttp.WriteResponse(ctx, resp, resp.GetData(), err)
}
