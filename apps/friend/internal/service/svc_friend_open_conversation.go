package service

import (
	"context"
	"errors"
	"fmt"

	"github.com/go-sql-driver/mysql"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"gorm.io/gorm"

	"lark/domain/po"
	"lark/pkg/common/xmysql"
	"lark/pkg/constant"
	dto "lark/pkg/proto/dto_friend"
	group "lark/pkg/proto/dto_group"
	pb "lark/pkg/proto/pb_friend"
)

const (
	// privateConversationAttempts 是并发首次打开私聊时允许的整笔事务尝试次数。
	privateConversationAttempts = 3
	// mysqlErrLockWaitTimeout 表示 MySQL 等待事务锁超时。
	mysqlErrLockWaitTimeout = 1205
	// mysqlErrDeadlock 表示 MySQL 检测到事务死锁。
	mysqlErrDeadlock = 1213
)

func (s *friendService) OpenConversation(ctx context.Context, req *pb.OpenConversationReq) (*pb.OpenConversationResp, error) {
	ticket, err := s.cache.Invalidate(ctx, "friend")
	if err != nil {
		return nil, status.Errorf(codes.Unavailable, "invalidate private conversation: %v", err)
	}
	defer s.scheduleCacheDelete(ticket)
	// Simultaneous first opens can deadlock on MySQL's unique-pair gap lock.
	// Retry the entire rolled-back transaction, never a partially executed write.
	for attempt := 0; attempt < privateConversationAttempts; attempt++ {
		resp, err := s.openPrivateConversation(ctx, req)
		if err == nil {
			return resp, nil
		}
		if !isPrivateLockConflict(err) || attempt+1 == privateConversationAttempts {
			return nil, status.Errorf(codes.Internal, "open private conversation: %v", err)
		}
		if err := ctx.Err(); err != nil {
			return nil, status.FromContextError(err).Err()
		}
	}
	return nil, status.Error(codes.Aborted, "private conversation changed concurrently")
}

func (s *friendService) openPrivateConversation(ctx context.Context, req *pb.OpenConversationReq) (*pb.OpenConversationResp, error) {
	uid, target := uint64(req.Uid), req.TargetUid
	if uid == target {
		return &pb.OpenConversationResp{Code: constant.FRIEND_RESULT_FORBIDDEN, Msg: "请选择好友发起私聊"}, nil
	}
	now := uint64(s.nowMillis())
	tx, err := xmysql.BeginTx(ctx, s.db)
	if err != nil {
		return nil, fmt.Errorf("begin private conversation: %w", err)
	}
	defer xmysql.Rollback(tx)
	if err := s.lockPair(ctx, tx, uid, target, now); err != nil {
		return nil, fmt.Errorf("lock private pair: %w", err)
	}
	pairs := [][2]uint64{{min(uid, target), max(uid, target)}, {max(uid, target), min(uid, target)}}
	friends := make([]*dto.Friend, 0, 2)
	for _, pair := range pairs {
		if pair[0] != uid {
			friends = append(friends, nil)
			continue
		}
		row, err := s.friends.GetTx(ctx, tx, pair[0], pair[1])
		if errors.Is(err, gorm.ErrRecordNotFound) || err == nil && row.DeletedTs != 0 {
			return &pb.OpenConversationResp{Code: constant.FRIEND_RESULT_NOT_FOUND, Msg: "对方不在你的好友列表中"}, nil
		}
		if err != nil {
			return nil, fmt.Errorf("lock private friendship: %w", err)
		}
		friends = append(friends, row)
	}
	id, err := s.ensurePrivateConversation(ctx, tx, uid, target, friends, now, false)
	if err != nil {
		return nil, err
	}
	if err := xmysql.Commit(tx); err != nil {
		return nil, fmt.Errorf("commit private conversation: %w", err)
	}
	return &pb.OpenConversationResp{Data: &pb.OpenConversationData{ConvId: id}}, nil
}

// ensurePrivateConversation 复用唯一私聊及原有历史边界、备注和个人设置。
func (s *friendService) ensurePrivateConversation(ctx context.Context, tx *gorm.DB, uid uint64, target uint64, friends []*dto.Friend, now uint64, restoreBoth bool) (uint64, error) {
	pairs := [][2]uint64{{min(uid, target), max(uid, target)}, {max(uid, target), min(uid, target)}}
	conversation, err := s.conversations.LockPrivateTx(ctx, tx, min(uid, target), max(uid, target))
	if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
		return 0, fmt.Errorf("find private conversation: %w", err)
	}
	id := uint64(0)
	if conversation != nil {
		id = conversation.ConvId
	} else {
		low, high := min(uid, target), max(uid, target)
		created := &po.Conversation{CreatorUid: uid, ConvType: constant.ConversationTypePrivate, PrivateUidLow: &low, PrivateUidHigh: &high, MemberCount: 2, MemberVer: 1, CreatedTs: now, UpdatedTs: now}
		if err := s.conversations.CreateTx(ctx, tx, created); err != nil {
			return 0, err
		}
		id = created.ConvId
		for _, pair := range pairs {
			if err := s.members.CreateTx(ctx, tx, &po.ConversationMember{ConvId: id, MemberUid: pair[0], MemberVer: 1, JoinedTs: now, CreatedTs: now, UpdatedTs: now}); err != nil {
				return 0, err
			}
		}
	}
	for i, pair := range pairs {
		// 显式打开只维护操作者；不能恢复已单向删除自己的对方列表项。
		if !restoreBoth && pair[0] != uid {
			continue
		}
		friend := friends[i]
		if friend.ConvId != id {
			version, err := s.states.AdvanceTx(ctx, tx, pair[0], po.UserListTypeFriend, now)
			if err != nil {
				return 0, err
			}
			if err := s.friends.UpdateTx(ctx, tx, pair[0], pair[1], map[string]any{"conv_id": id, "ver": version, "updated_ts": now}); err != nil {
				return 0, err
			}
		}
		member := &group.ConversationMember{ConvId: id, MemberUid: pair[0], MemberStatus: constant.ConversationMemberActive}
		if conversation != nil {
			member, err = s.members.LockTx(ctx, tx, id, pair[0])
			if err != nil {
				return 0, fmt.Errorf("lock existing private member: %w", err)
			}
			if member.MemberStatus != constant.ConversationMemberActive {
				return 0, fmt.Errorf("existing private member is inactive")
			}
		}
		hidden := false
		if !restoreBoth {
			block, err := s.blocks.GetTx(ctx, tx, pair[0], pair[1])
			if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
				return 0, fmt.Errorf("read private conversation blacklist: %w", err)
			}
			hidden = block != nil && block.DeletedTs == 0
		}
		if err := s.restorePrivateProjection(ctx, tx, member, friend.Remark, hidden, now); err != nil {
			return 0, err
		}
	}
	return id, nil
}

// 调用方已锁定或创建成员。已有私聊恢复时不能放宽任一侧记录的历史边界。
func (s *friendService) restorePrivateProjection(ctx context.Context, tx *gorm.DB, member *group.ConversationMember, remark string, hidden bool, now uint64) error {
	uid, id := member.MemberUid, member.ConvId
	removedTs := uint64(0)
	if hidden {
		removedTs = now
	}
	personal, err := s.personal.GetTx(ctx, tx, uid, id)
	if errors.Is(err, gorm.ErrRecordNotFound) {
		if err := s.personal.CreateTx(ctx, tx, &po.UserConversation{
			Uid: uid, ConvId: id, ConvType: constant.ConversationTypePrivate,
			Role: member.Role, MinVisibleSeq: member.MinVisibleSeq, ClearSeq: member.ClearSeq,
			Remark: remark, StateVer: 1, CreatedTs: now, UpdatedTs: now,
			RemovedTs: removedTs,
		}); err != nil {
			return err
		}
		return s.syncPending.EnqueueTx(ctx, tx, uid, id)
	}
	if err != nil {
		return err
	}
	if personal.MemberStatus != constant.ConversationMemberActive {
		return fmt.Errorf("private conversation projection is inactive")
	}
	if hidden && personal.RemovedTs != 0 {
		removedTs = personal.RemovedTs
	}
	minimum := max(personal.MinVisibleSeq, member.MinVisibleSeq)
	clearSeq := max(personal.ClearSeq, member.ClearSeq)
	if minimum != member.MinVisibleSeq || clearSeq != member.ClearSeq {
		if err := s.members.UpdateTx(ctx, tx, id, uid, map[string]any{
			"min_visible_seq": minimum, "clear_seq": clearSeq, "updated_ts": now,
		}); err != nil {
			return err
		}
	}
	if personal.RemovedTs == removedTs && personal.DeletedTs == 0 && personal.Role == member.Role &&
		personal.MinVisibleSeq == minimum && personal.ClearSeq == clearSeq {
		return nil
	}
	if err := s.personal.UpdateTx(ctx, tx, uid, id, map[string]any{
		"min_visible_seq": minimum, "clear_seq": clearSeq, "role": member.Role,
		"deleted_ts": 0, "removed_ts": removedTs, "updated_ts": now,
	}); err != nil {
		return err
	}
	return s.syncPending.EnqueueTx(ctx, tx, uid, id)
}

func isPrivateLockConflict(err error) bool {
	var databaseError *mysql.MySQLError
	return errors.As(err, &databaseError) && (databaseError.Number == mysqlErrDeadlock || databaseError.Number == mysqlErrLockWaitTimeout)
}
