package router

import (
	"lark/apps/interfaces/internal/ctrl/ctrl_friend"

	"github.com/gin-gonic/gin"
	"go.uber.org/fx"
)

var friendRoutes = fx.Invoke(registerFriendRoutes)

func registerFriendRoutes(groups *Groups, ctrl *ctrl_friend.FriendCtrl) {
	registerFriendRouter(groups.Private, ctrl)
}
func registerFriendRouter(group *gin.RouterGroup, ctrl *ctrl_friend.FriendCtrl) {
	r := group.Group("friend")
	r.POST("send_request", ctrl.SendRequest)
	r.POST("open_conversation", ctrl.OpenConversation)
	r.GET("request_list", ctrl.RequestList)
	r.POST("accept_request", ctrl.AcceptRequest)
	r.POST("reject_request", ctrl.RejectRequest)
	r.POST("delete", ctrl.Delete)
	r.GET("list", ctrl.List)
	r.GET("detail", ctrl.Detail)
	r.POST("update_remark", ctrl.UpdateRemark)
	r.GET("relation", ctrl.Relation)
	r.POST("block", ctrl.Block)
	r.POST("unblock", ctrl.Unblock)
	r.GET("blocked_list", ctrl.BlockedList)
}
