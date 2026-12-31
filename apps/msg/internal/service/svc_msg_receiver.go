package service

import (
	"lark/pkg/constant"
	dto "lark/pkg/proto/dto_msg"
)

func privateReceiver(access *dto.Access, uid uint64) uint64 {
	if access == nil || access.ConvType != constant.ConversationTypePrivate {
		return 0
	}
	if access.PrivateUidLow == uid {
		return access.PrivateUidHigh
	}
	return access.PrivateUidLow
}
