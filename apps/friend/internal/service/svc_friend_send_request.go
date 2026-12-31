package service

import (
	"context"
	"errors"
	"fmt"
	"time"

	"lark/domain/po"
	"lark/pkg/common/xmysql"
	"lark/pkg/common/xsnowflake"
	"lark/pkg/constant"
	dto "lark/pkg/proto/dto_friend"
	pb "lark/pkg/proto/pb_friend"
	userpb "lark/pkg/proto/pb_user"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"gorm.io/gorm"
)

// requestValidity 是待审批申请的有效期。
const requestValidity = 7 * 24 * time.Hour

func (s *friendService) sendRequestOnce(ctx context.Context, req *pb.SendRequestReq) (*pb.SendRequestResp, error) {
	uid, now := uint64(req.Uid), uint64(s.nowMillis())
	if uid == req.TargetUid {
		return &pb.SendRequestResp{Code: constant.FRIEND_RESULT_INVALID, Msg: "不能添加自己"}, nil
	}
	exists, err := s.users.Exists(ctx, &userpb.ExistsReq{Uids: []uint64{req.TargetUid}})
	if err != nil {
		return nil, status.Errorf(codes.Unavailable, "query friend target: %v", err)
	}
	if exists == nil || exists.Code != 0 || !exists.GetData().GetAllExist() {
		return &pb.SendRequestResp{Code: constant.FRIEND_RESULT_NOT_FOUND, Msg: "用户不存在"}, nil
	}
	policy, err := s.users.Config(ctx, &userpb.ConfigReq{Uid: int64(req.TargetUid)})
	if err != nil {
		return nil, status.Errorf(codes.Unavailable, "query friend policy: %v", err)
	}
	if policy.Code != 0 || policy.Data == nil {
		return &pb.SendRequestResp{Code: constant.FRIEND_RESULT_NOT_FOUND, Msg: "用户配置不存在"}, nil
	}
	if policy.Data.FriendPolicy == constant.FriendPolicyDeny {
		return &pb.SendRequestResp{Code: constant.FRIEND_RESULT_FORBIDDEN, Msg: "对方禁止添加好友"}, nil
	}
	tx, err := xmysql.BeginTx(ctx, s.db)
	if err != nil {
		return nil, fmt.Errorf("begin friend request: %w", err)
	}
	defer xmysql.Rollback(tx)
	if err := s.lockPair(ctx, tx, uid, req.TargetUid, now); err != nil {
		return nil, fmt.Errorf("lock friend request pair: %w", err)
	}
	ownBlocked, targetBlocked, err := s.pairBlocks(ctx, tx, uid, req.TargetUid)
	if err != nil {
		return nil, fmt.Errorf("query request blocks: %w", err)
	}
	if ownBlocked {
		return &pb.SendRequestResp{Code: constant.FRIEND_RESULT_FORBIDDEN, Msg: "黑名单关系禁止添加"}, nil
	}
	friend, err := s.friends.GetTx(ctx, tx, uid, req.TargetUid)
	if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, fmt.Errorf("query existing friend: %w", err)
	}
	// 被对方拉黑后，仅允许已单向删除好友的一方申请恢复；必须由保留关系的一方明确同意。
	if targetBlocked {
		if friend != nil && friend.DeletedTs == 0 {
			return &pb.SendRequestResp{Code: constant.FRIEND_RESULT_FORBIDDEN, Msg: "对方已将你加入黑名单"}, nil
		}
		reverse, err := s.friends.GetTx(ctx, tx, req.TargetUid, uid)
		if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, fmt.Errorf("query blocked reapplication relationship: %w", err)
		}
		if reverse == nil || reverse.DeletedTs != 0 {
			return &pb.SendRequestResp{Code: constant.FRIEND_RESULT_FORBIDDEN, Msg: "黑名单关系禁止添加"}, nil
		}
	}
	if friend != nil && friend.DeletedTs == 0 {
		// 单向关系仍可申请恢复；双方均有效时才视为重复添加。
		reverse, err := s.friends.GetTx(ctx, tx, req.TargetUid, uid)
		if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, fmt.Errorf("query reverse existing friend: %w", err)
		}
		if reverse != nil && reverse.DeletedTs == 0 {
			return &pb.SendRequestResp{Code: constant.FRIEND_RESULT_CONFLICT, Msg: "已经是好友"}, nil
		}
	}
	pending, err := s.requests.PendingTx(ctx, tx, min(uid, req.TargetUid), max(uid, req.TargetUid), now)
	if err != nil {
		return nil, fmt.Errorf("query pending pair: %w", err)
	}
	if len(pending) > 0 {
		if err := xmysql.Commit(tx); err != nil {
			return nil, fmt.Errorf("commit pending request: %w", err)
		}
		return &pb.SendRequestResp{Data: pending[0]}, nil
	}
	row := &po.FriendRequest{
		RequestId:   uint64(xsnowflake.NewSnowflakeID()),
		SenderUid:   uid,
		ReceiverUid: req.TargetUid,
		RequestMsg:  req.RequestMsg,
		Source:      req.Source,
		ExpiresTs:   now + uint64(requestValidity.Milliseconds()),
		CreatedTs:   now,
		UpdatedTs:   now,
	}
	var convID, memberVer uint64
	if policy.Data.FriendPolicy == constant.FriendPolicyAllow && !targetBlocked {
		row.Status = constant.SocialRequestAccepted
		row.HandledTs = now
		convID, memberVer, err = s.establishFriendship(ctx, tx, uid, req.TargetUid, req.Source, now)
		if err != nil {
			return nil, fmt.Errorf("establishFriendship direct friendship: %w", err)
		}
	}
	if err := s.requests.CreateTx(ctx, tx, row); err != nil {
		return nil, fmt.Errorf("create friend request: %w", err)
	}
	if err := xmysql.Commit(tx); err != nil {
		return nil, fmt.Errorf("commit friend request: %w", err)
	}
	s.notifyRequest(ctx, row, convID, memberVer)
	return &pb.SendRequestResp{Data: &dto.FriendRequest{
		RequestId:   row.RequestId,
		SenderUid:   uid,
		ReceiverUid: req.TargetUid,
		RequestMsg:  req.RequestMsg,
		Source:      req.Source,
		Status:      row.Status,
		ExpiresTs:   row.ExpiresTs,
		CreatedTs:   now,
		UpdatedTs:   now,
		HandledTs:   row.HandledTs,
	}}, nil
}

func (s *friendService) SendRequest(ctx context.Context, req *pb.SendRequestReq) (*pb.SendRequestResp, error) {
	ticket, err := s.cache.Invalidate(ctx, "friend")
	if err != nil {
		return nil, status.Errorf(codes.Unavailable, "invalidate friend send_request: %v", err)
	}
	defer s.scheduleCacheDelete(ticket)
	return s.sendRequest(ctx, req)
}

// sendRequest 重试已整体回滚的私聊关系事务，沿用私聊唯一索引并发规则。
func (s *friendService) sendRequest(ctx context.Context, req *pb.SendRequestReq) (*pb.SendRequestResp, error) {
	for attempt := 0; attempt < privateConversationAttempts; attempt++ {
		resp, err := s.sendRequestOnce(ctx, req)
		if err == nil {
			return resp, nil
		}
		if !isPrivateLockConflict(err) || attempt+1 == privateConversationAttempts {
			if status.Code(err) != codes.Unknown {
				return nil, err
			}
			return nil, status.Errorf(codes.Internal, "send_request: %v", err)
		}
		if err := ctx.Err(); err != nil {
			return nil, status.FromContextError(err).Err()
		}
	}
	return nil, status.Error(codes.Aborted, "private friendship changed concurrently")
}
