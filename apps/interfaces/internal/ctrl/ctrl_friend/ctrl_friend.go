package ctrl_friend

import client "lark/apps/friend/client"

type FriendCtrl struct{ client client.FriendClient }

func NewFriendCtrl(c client.FriendClient) *FriendCtrl { return &FriendCtrl{client: c} }
