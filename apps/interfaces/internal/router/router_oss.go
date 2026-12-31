package router

import (
	"go.uber.org/fx"
	"lark/apps/interfaces/internal/ctrl/ctrl_oss"
)

var ossRoutes = fx.Invoke(registerOSSRoutes)

func registerOSSRoutes(groups *Groups, ctrl *ctrl_oss.OSSCtrl) {
	router := groups.Private.Group("oss")
	router.POST("upload_file", ctrl.UploadFile)
	router.POST("upload_image", ctrl.UploadImage)
	router.POST("upload_avatar", ctrl.UploadAvatar)
	router.GET("resolve", ctrl.Resolve)
}
