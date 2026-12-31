package router

import (
	"github.com/gin-gonic/gin"
	"go.uber.org/fx"

	"lark/apps/interfaces/internal/ctrl/ctrl_user"
)

var userRoutes = fx.Invoke(ctrl_user.RegisterValidation, registerUserRoutes)

func registerUserRoutes(groups *Groups, ctrl *ctrl_user.UserCtrl) {
	registerUserOpenRouter(groups.Open, ctrl)
	registerUserRouter(groups.Private, ctrl)
}

func registerUserRouter(group *gin.RouterGroup, ctrl *ctrl_user.UserCtrl) {
	router := group.Group("user")
	router.POST("sign_out", ctrl.SignOut)
	router.POST("update_password", ctrl.UpdatePassword)
	router.POST("delete", ctrl.Delete)
	router.POST("update", ctrl.Update)
	router.GET("detail", ctrl.Detail)
	router.GET("search", ctrl.Search)
	router.GET("config", ctrl.Config)
	router.POST("update_config", ctrl.UpdateConfig)
	router.GET("device_list", ctrl.DeviceList)
	router.POST("remove_device", ctrl.RemoveDevice)
	router.POST("issue_ws_token", ctrl.IssueWsToken)
}

func registerUserOpenRouter(group *gin.RouterGroup, ctrl *ctrl_user.UserCtrl) {
	router := group.Group("user")
	router.GET("app_config", ctrl.AppConfig)
	router.POST("sign_up", ctrl.SignUp)
	router.POST("sign_in", ctrl.SignIn)
	router.POST("send_code", ctrl.SendCode)
	router.POST("reset_password", ctrl.ResetPassword)
	router.POST("refresh_token", ctrl.RefreshToken)
}
