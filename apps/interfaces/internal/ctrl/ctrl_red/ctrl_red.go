package ctrl_red

import client "lark/apps/red/client"

type RedCtrl struct{ client client.RedClient }

func NewRedCtrl(c client.RedClient) *RedCtrl { return &RedCtrl{client: c} }
