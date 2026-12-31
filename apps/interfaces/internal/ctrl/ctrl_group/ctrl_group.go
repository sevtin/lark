package ctrl_group

import client "lark/apps/group/client"

type GroupCtrl struct{ client client.GroupClient }

func NewGroupCtrl(c client.GroupClient) *GroupCtrl { return &GroupCtrl{client: c} }
