package cache

import (
	"context"
	"strconv"

	"lark/pkg/proto/dto_user"
)

const SenderDisplayScope = "sender_display"

// SenderDisplay 按 UID 共享发送者公开资料，不缓存成员权限或私人备注。
func SenderDisplay(ctx context.Context, queries SocialQueryCache, uid int64, load func(context.Context, int64) (*dto_user.UserDisplay, error)) (*dto_user.UserDisplay, error) {
	var profile dto_user.UserDisplay
	err := queries.Read(ctx, SenderDisplayScope, strconv.FormatInt(uid, 10), &profile, func(ctx context.Context) (any, error) {
		return load(ctx, uid)
	})
	if err != nil {
		return nil, err
	}
	return &profile, nil
}
