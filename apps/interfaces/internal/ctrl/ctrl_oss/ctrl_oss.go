package ctrl_oss

import (
	oss_client "lark/apps/oss/client"
)

type OSSCtrl struct{ client oss_client.OSSClient }

func NewOSSCtrl(client oss_client.OSSClient) *OSSCtrl { return &OSSCtrl{client: client} }
