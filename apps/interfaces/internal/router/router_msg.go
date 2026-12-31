package router

import (
	"github.com/gin-gonic/gin"
	"go.uber.org/fx"
	"lark/apps/interfaces/internal/ctrl/ctrl_msg"
)

var msgRoutes = fx.Invoke(registerMsgRoutes)

func registerMsgRoutes(groups *Groups, ctrl *ctrl_msg.MsgCtrl) {
	registerMsgRouter(groups.Private, ctrl)
}

func registerMsgRouter(group *gin.RouterGroup, ctrl *ctrl_msg.MsgCtrl) {
	router := group.Group("msg")
	router.POST("send", ctrl.Send)
	router.POST("mark_read", ctrl.MarkRead)
	router.POST("recall", ctrl.Recall)
	router.POST("update", ctrl.Update)
	router.POST("delete", ctrl.Delete)
	router.POST("pin", ctrl.Pin)
	router.POST("unpin", ctrl.Unpin)
	router.POST("forward", ctrl.Forward)
	router.POST("batch_forward", ctrl.BatchForward)
}
