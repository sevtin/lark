package service

import (
	"context"
	"errors"
	"fmt"

	"lark/pkg/common/xmysql"
	"lark/pkg/constant"
	pb "lark/pkg/proto/pb_friend"
	msgpb "lark/pkg/proto/pb_msg"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"gorm.io/gorm"
)

func (s *friendService) acceptRequestOnce(ctx context.Context, req *pb.AcceptRequestReq) (*pb.AcceptRequestResp, error) {
	row, err := s.requests.Get(ctx, req.RequestId)
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return &pb.AcceptRequestResp{Code: constant.FRIEND_RESULT_NOT_FOUND, Msg: "申请不存在"}, nil
	}
	if err != nil {
		return nil, fmt.Errorf("query friend request: %w", err)
	}
	if row.ReceiverUid != uint64(req.Uid) {
		return &pb.AcceptRequestResp{Code: constant.FRIEND_RESULT_FORBIDDEN, Msg: "只能处理收到的申请"}, nil
	}
	now := uint64(s.nowMillis())
	tx, err := xmysql.BeginTx(ctx, s.db)
	if err != nil {
		return nil, fmt.Errorf("begin accept_request: %w", err)
	}
	defer xmysql.Rollback(tx)
	if err := s.lockPair(ctx, tx, row.SenderUid, row.ReceiverUid, now); err != nil {
		return nil, fmt.Errorf("lock approval pair: %w", err)
	}
	row, err = s.requests.GetTx(ctx, tx, req.RequestId)
	if err != nil {
		return nil, fmt.Errorf("lock friend request: %w", err)
	}
	if row.Status != constant.SocialRequestPending {
		return &pb.AcceptRequestResp{Code: constant.FRIEND_RESULT_CONFLICT, Msg: "申请已处理"}, nil
	}
	if row.ExpiresTs > 0 && row.ExpiresTs <= now {
		if err := s.requests.UpdateTx(ctx, tx, req.RequestId, map[string]any{"status": constant.SocialRequestExpired, "handled_ts": now, "updated_ts": now}); err != nil {
			return nil, fmt.Errorf("expire friend approval: %w", err)
		}
		if err := xmysql.Commit(tx); err != nil {
			return nil, fmt.Errorf("commit expiration: %w", err)
		}
		return &pb.AcceptRequestResp{Code: constant.FRIEND_RESULT_CONFLICT, Msg: "申请已过期"}, nil
	}
	senderBlocked, receiverBlocked, err := s.pairBlocks(ctx, tx, row.SenderUid, row.ReceiverUid)
	if err != nil {
		return nil, fmt.Errorf("query acceptance blocks: %w", err)
	}
	if senderBlocked {
		return &pb.AcceptRequestResp{Code: constant.FRIEND_RESULT_FORBIDDEN, Msg: "黑名单关系禁止添加"}, nil
	}
	// 同意申请是接收方明确恢复关系的操作，与解除其对申请人的拉黑一起提交。
	if receiverBlocked {
		if err := s.blocks.UpdateTx(ctx, tx, row.ReceiverUid, row.SenderUid, map[string]any{"deleted_ts": now, "updated_ts": now}); err != nil {
			return nil, fmt.Errorf("remove approval receiver blacklist: %w", err)
		}
	}
	convID, memberVer, err := s.establishFriendship(ctx, tx, row.SenderUid, row.ReceiverUid, row.Source, now)
	if err != nil {
		return nil, fmt.Errorf("establishFriendship accepted friendship: %w", err)
	}
	if receiverBlocked {
		if err := s.advanceBlockedContact(ctx, tx, row.ReceiverUid, row.SenderUid, now); err != nil {
			return nil, fmt.Errorf("restore approved blocked contact: %w", err)
		}
		if err := s.setBlockedConversation(ctx, tx, row.ReceiverUid, row.SenderUid, false, now); err != nil {
			return nil, fmt.Errorf("restore approved blocked conversation: %w", err)
		}
	}
	if err := s.requests.UpdateTx(ctx, tx, req.RequestId, map[string]any{"status": constant.SocialRequestAccepted, "handler_uid": req.Uid, "handle_msg": req.HandleMsg, "handled_ts": now, "updated_ts": now}); err != nil {
		return nil, fmt.Errorf("handle friend request: %w", err)
	}
	if err := xmysql.Commit(tx); err != nil {
		return nil, fmt.Errorf("commit accept_request: %w", err)
	}
	if convID != 0 {
		s.relationTips.Send(ctx, convID, constant.ConversationTypePrivate, memberVer, msgpb.MsgOperation_MSG_OPERATION_FRIEND_ESTABLISHED, row.SenderUid, []uint64{row.ReceiverUid}, now)
	}
	return &pb.AcceptRequestResp{}, nil
}

func (s *friendService) AcceptRequest(ctx context.Context, req *pb.AcceptRequestReq) (*pb.AcceptRequestResp, error) {
	ticket, err := s.cache.Invalidate(ctx, "friend")
	if err != nil {
		return nil, status.Errorf(codes.Unavailable, "invalidate friend accept_request: %v", err)
	}
	defer s.scheduleCacheDelete(ticket)
	return s.acceptRequest(ctx, req)
}

// acceptRequest 重试已整体回滚的私聊关系事务，沿用私聊唯一索引并发规则。
func (s *friendService) acceptRequest(ctx context.Context, req *pb.AcceptRequestReq) (*pb.AcceptRequestResp, error) {
	for attempt := 0; attempt < privateConversationAttempts; attempt++ {
		resp, err := s.acceptRequestOnce(ctx, req)
		if err == nil {
			return resp, nil
		}
		if !isPrivateLockConflict(err) || attempt+1 == privateConversationAttempts {
			if status.Code(err) != codes.Unknown {
				return nil, err
			}
			return nil, status.Errorf(codes.Internal, "accept_request: %v", err)
		}
		if err := ctx.Err(); err != nil {
			return nil, status.FromContextError(err).Err()
		}
	}
	return nil, status.Error(codes.Aborted, "private friendship changed concurrently")
}
