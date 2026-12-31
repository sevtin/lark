package service

import (
	"context"
	"errors"

	"gorm.io/gorm"

	"lark/pkg/common/xmysql"
	"lark/pkg/constant"
	pb "lark/pkg/proto/pb_conversation"
)

// Clear updates both history boundaries under the conversation and member locks.
func (s *conversationService) Clear(ctx context.Context, req *pb.ClearReq) (*pb.ClearResp, error) {
	tx, err := xmysql.BeginTx(ctx, s.query.DB)
	if err != nil {
		return nil, queryError("begin conversation state", err)
	}
	defer xmysql.Rollback(tx)
	conv, err := s.conversations.LockTx(ctx, tx, req.ConvId)
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return &pb.ClearResp{Code: constant.CONVERSATION_RESULT_NOT_FOUND, Msg: "会话不存在"}, nil
	}
	if err != nil {
		return nil, queryError("lock conversation", err)
	}
	if conv.ConvType != req.ConvType {
		return &pb.ClearResp{Code: constant.CONVERSATION_RESULT_PERMISSION_DENIED, Msg: "会话类型不匹配"}, nil
	}
	member, err := s.members.LockTx(ctx, tx, req.ConvId, uint64(req.Uid))
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return &pb.ClearResp{Code: constant.CONVERSATION_RESULT_PERMISSION_DENIED, Msg: "不是有效会话成员"}, nil
	}
	if err != nil {
		return nil, queryError("lock conversation member", err)
	}
	if member.MemberStatus != 0 {
		return &pb.ClearResp{Code: constant.CONVERSATION_RESULT_PERMISSION_DENIED, Msg: "不是有效会话成员"}, nil
	}
	row, err := s.query.Users.GetTx(ctx, tx, uint64(req.Uid), req.ConvId)
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return &pb.ClearResp{Code: constant.CONVERSATION_RESULT_NOT_FOUND, Msg: "个人会话不存在"}, nil
	}
	if err != nil {
		return nil, queryError("lock personal conversation", err)
	}
	// Message head is read before updating the conversation DB. Later commits remain visible.
	seq, err := s.messageHead(ctx, req.ConvId)
	if err != nil {
		return nil, queryError("read clear watermark", err)
	}
	seq = max(seq, row.ClearSeq, member.ClearSeq)
	if err := s.members.UpdateTx(ctx, tx, req.ConvId, uint64(req.Uid), map[string]any{"clear_seq": seq}); err != nil {
		return nil, queryError("advance member clear watermark", err)
	}
	values := map[string]any{
		"clear_seq":   seq,
		"unread_mark": 0,
		"updated_ts":  uint64(s.nowMillis()),
	}
	if err := s.query.Users.UpdateTx(ctx, tx, uint64(req.Uid), req.ConvId, values); err != nil {
		return nil, queryError("update personal conversation", err)
	}
	if err := s.query.Pending.EnqueueTx(ctx, tx, uint64(req.Uid), req.ConvId); err != nil {
		return nil, queryError("enqueue personal clear", err)
	}
	if err := xmysql.Commit(tx); err != nil {
		return nil, queryError("commit conversation state", err)
	}
	return &pb.ClearResp{Data: &pb.StateData{StateVer: row.StateVer + 1}}, nil
}
