package router

import (
	"go.uber.org/fx"
	"lark/apps/interfaces/internal/ctrl/ctrl_conversation"
)

var conversationRoutes = fx.Invoke(registerConversationRoutes)

func registerConversationRoutes(groups *Groups, ctrl *ctrl_conversation.ConversationCtrl) {
	router := groups.Private.Group("conversation")
	router.POST("list", ctrl.List)
	router.POST("details", ctrl.Details)
	router.GET("sync", ctrl.Sync)
	router.POST("pin", ctrl.Pin)
	router.POST("unpin", ctrl.Unpin)
	router.POST("mute", ctrl.Mute)
	router.POST("unmute", ctrl.Unmute)
	router.POST("mark_unread", ctrl.MarkUnread)
	router.GET("unread_count", ctrl.UnreadCount)
	router.POST("clear", ctrl.Clear)
}
