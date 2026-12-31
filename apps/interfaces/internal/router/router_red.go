package router

import (
	"github.com/gin-gonic/gin"
	"go.uber.org/fx"
	"lark/apps/interfaces/internal/ctrl/ctrl_red"
)

var redRoutes = fx.Invoke(registerRedRoutes)

func registerRedRoutes(groups *Groups, ctrl *ctrl_red.RedCtrl) {
	registerRedRouter(groups.Private, ctrl)
}
func registerRedRouter(group *gin.RouterGroup, ctrl *ctrl_red.RedCtrl) {
	r := group.Group("red")
	r.POST("send", ctrl.Send)
	r.POST("claim", ctrl.Claim)
	r.GET("detail", ctrl.Detail)
	r.GET("result", ctrl.Result)
	r.GET("sent_list", ctrl.SentList)
	r.GET("received_list", ctrl.ReceivedList)
}
