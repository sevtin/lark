package router

import (
	"github.com/gin-gonic/gin"
	"go.uber.org/fx"
	"lark/apps/interfaces/internal/ctrl/ctrl_wallet"
)

var walletRoutes = fx.Invoke(registerWalletRoutes)

func registerWalletRoutes(groups *Groups, ctrl *ctrl_wallet.WalletCtrl) {
	registerWalletRouter(groups.Private, ctrl)
}
func registerWalletRouter(group *gin.RouterGroup, ctrl *ctrl_wallet.WalletCtrl) {
	r := group.Group("wallet")
	r.GET("detail", ctrl.Detail)
	r.GET("security", ctrl.Security)
	r.POST("set_pay_password", ctrl.SetPayPassword)
	r.POST("change_pay_password", ctrl.ChangePayPassword)
	r.POST("recharge", ctrl.Recharge)
	r.POST("withdraw", ctrl.Withdraw)
	r.POST("transfer", ctrl.Transfer)
	r.POST("receive_transfer", ctrl.ReceiveTransfer)
	r.POST("return_transfer", ctrl.ReturnTransfer)
	r.GET("transfer_detail", ctrl.TransferDetail)
	r.GET("result", ctrl.Result)
	r.GET("flow_list", ctrl.FlowList)
	r.GET("transfer_list", ctrl.TransferList)
	r.GET("recharge_list", ctrl.RechargeList)
	r.GET("withdrawal_list", ctrl.WithdrawalList)
}
