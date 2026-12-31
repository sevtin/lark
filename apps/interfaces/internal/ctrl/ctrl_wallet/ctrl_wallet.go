package ctrl_wallet

import client "lark/apps/wallet/client"

type WalletCtrl struct{ client client.WalletClient }

func NewWalletCtrl(c client.WalletClient) *WalletCtrl { return &WalletCtrl{client: c} }
