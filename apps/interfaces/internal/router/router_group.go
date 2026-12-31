package router

import (
	"lark/apps/interfaces/internal/ctrl/ctrl_group"

	"github.com/gin-gonic/gin"
	"go.uber.org/fx"
)

var groupRoutes = fx.Invoke(registerGroupRoutes)

func registerGroupRoutes(groups *Groups, ctrl *ctrl_group.GroupCtrl) {
	registerGroupRouter(groups.Private, ctrl)
}
func registerGroupRouter(group *gin.RouterGroup, ctrl *ctrl_group.GroupCtrl) {
	r := group.Group("group")
	r.POST("create", ctrl.Create)
	r.GET("member_task_status", ctrl.MemberTaskStatus)
	r.POST("update", ctrl.Update)
	r.GET("detail", ctrl.Detail)
	r.GET("card", ctrl.Card)
	r.GET("list", ctrl.List)
	r.GET("search", ctrl.Search)
	r.POST("send_request", ctrl.SendRequest)
	r.GET("request_list", ctrl.RequestList)
	r.POST("accept_request", ctrl.AcceptRequest)
	r.POST("reject_request", ctrl.RejectRequest)
	r.POST("add_member", ctrl.AddMember)
	r.POST("remove_member", ctrl.RemoveMember)
	r.GET("member_list", ctrl.MemberList)
	r.GET("member_search", ctrl.MemberSearch)
	r.GET("member_detail", ctrl.MemberDetail)
	r.GET("self_detail", ctrl.SelfDetail)
	r.POST("update_nickname", ctrl.UpdateNickname)
	r.POST("add_admin", ctrl.AddAdmin)
	r.POST("remove_admin", ctrl.RemoveAdmin)
	r.POST("transfer_ownership", ctrl.TransferOwnership)
	r.POST("mute_member", ctrl.MuteMember)
	r.POST("unmute_member", ctrl.UnmuteMember)
	r.POST("mute_all", ctrl.MuteAll)
	r.POST("unmute_all", ctrl.UnmuteAll)
	r.GET("notice", ctrl.Notice)
	r.POST("update_notice", ctrl.UpdateNotice)
	r.GET("config", ctrl.Config)
	r.POST("update_config", ctrl.UpdateConfig)
	r.POST("leave", ctrl.Leave)
	r.POST("dissolve", ctrl.Dissolve)
}
