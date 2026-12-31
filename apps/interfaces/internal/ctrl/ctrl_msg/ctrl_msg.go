package ctrl_msg

import msg_client "lark/apps/msg/client"

type MsgCtrl struct{ client msg_client.MsgClient }

func NewMsgCtrl(client msg_client.MsgClient) *MsgCtrl { return &MsgCtrl{client: client} }
