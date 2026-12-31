package router

import (
	"go.uber.org/fx"
	"lark/apps/interfaces/internal/ctrl/ctrl_history"
)

var historyRoutes = fx.Invoke(registerHistoryRoutes)

func registerHistoryRoutes(groups *Groups, ctrl *ctrl_history.HistoryCtrl) {
	router := groups.Private.Group("history")
	router.GET("list", ctrl.List)
	router.GET("sync", ctrl.Sync)
	router.POST("batch_get", ctrl.BatchGet)
	router.GET("result", ctrl.Result)
	router.GET("pinned_list", ctrl.PinnedList)
	router.GET("reader_list", ctrl.ReaderList)
}
