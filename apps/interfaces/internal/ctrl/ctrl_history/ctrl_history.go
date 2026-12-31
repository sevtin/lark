package ctrl_history

import history_client "lark/apps/history/client"

type HistoryCtrl struct{ client history_client.HistoryClient }

func NewHistoryCtrl(client history_client.HistoryClient) *HistoryCtrl {
	return &HistoryCtrl{client: client}
}
