package service

import (
	"context"
	"errors"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"gorm.io/gorm"

	"lark/pkg/common/xmysql"
	"lark/pkg/constant"
	pb "lark/pkg/proto/pb_conversation"
)

func (s *conversationService) updateSettings(ctx context.Context, uid int64, convID uint64, convType uint32, values map[string]any) (*pb.StateData, int32, string, error) {
	if uid <= 0 || convID == 0 {
		return nil, 0, "", status.Error(codes.InvalidArgument, "trusted identity and conversation are required")
	}
	conv, err := s.conversations.Get(ctx, convID)
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, constant.MSG_RESULT_NOT_FOUND, "会话不存在", nil
	}
	if err != nil {
		return nil, 0, "", queryError("query conversation", err)
	}
	if _, err := s.members.Get(ctx, convID, uint64(uid)); errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, constant.MSG_RESULT_PERMISSION_DENIED, "不是有效会话成员", nil
	} else if err != nil {
		return nil, 0, "", queryError("query member permissions", err)
	}
	if conv.ConvType != convType {
		return nil, constant.CONVERSATION_RESULT_PERMISSION_DENIED, "会话类型不匹配", nil
	}
	values["updated_ts"] = uint64(s.nowMillis())
	tx, err := xmysql.BeginTx(ctx, s.query.DB)
	if err != nil {
		return nil, 0, "", queryError("begin personal state", err)
	}
	defer xmysql.Rollback(tx)
	version, err := s.query.Users.SetStateTx(ctx, tx, uint64(uid), convID, values)
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, constant.CONVERSATION_RESULT_NOT_FOUND, "个人会话不存在", nil
	}
	if err != nil {
		return nil, 0, "", queryError("set personal conversation state", err)
	}
	if err := s.query.Pending.EnqueueTx(ctx, tx, uint64(uid), convID); err != nil {
		return nil, 0, "", queryError("enqueue personal state", err)
	}
	if err := xmysql.Commit(tx); err != nil {
		return nil, 0, "", queryError("commit personal state", err)
	}
	return &pb.StateData{StateVer: version}, 0, "", nil
}
