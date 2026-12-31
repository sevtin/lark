package service

import (
	"context"
	"crypto/sha256"
	"fmt"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"lark/domain/query"
	"lark/pkg/messagesync"
	"lark/pkg/msgpolicy"
	dto "lark/pkg/proto/dto_msg"
	pb "lark/pkg/proto/pb_history"
)

type positionScope uint8

const (
	sharedPosition positionScope = iota
	listPosition
)

type readSnapshot struct {
	hasDeletes bool
	version    query.HistoryPosition
	access     *dto.Access
	position   *pb.ReadPosition
}

func (r *readSnapshot) includesSeq(seq uint64) bool {
	return seq > r.position.HistoryLowerSeq && seq <= r.version.MsgSeq
}

// includesVersion 限制返回的正文和撤回状态。超出读前水位的版本由下一轮增量同步处理。
func (r *readSnapshot) includesVersion(seq uint64, changeSeq uint64) bool {
	return r.includesSeq(seq) && changeSeq <= r.version.EventSeq
}

func (s *historyService) readPosition(ctx context.Context, uid int64, convID uint64, convType uint32, scope positionScope) (*readSnapshot, int32, string, error) {
	if uid <= 0 || convID == 0 {
		return nil, 0, "", status.Error(codes.InvalidArgument, "trusted identity and conversation required")
	}
	// 必须先固定消息范围，再校验权限。并发读取可能在授权被撤销后才取得更新的水位。
	var source query.HistoryListPosition
	var positionErr error
	if scope == listPosition {
		source, positionErr = s.dependencies.Positions.ForViewer(ctx, convID, uint64(uid))
	} else {
		source.HistoryPosition, positionErr = s.dependencies.Positions.Current(ctx, convID)
	}
	if ctx.Err() != nil {
		return nil, 0, "", status.FromContextError(ctx.Err()).Err()
	}
	// 对未授权用户优先返回权限结果，不暴露消息库故障。
	access, err := s.routing.ReadAccess(ctx, uid, convID, convType)
	if err != nil {
		return nil, 0, "", err
	}
	if access.Code != 0 {
		return nil, access.Code, access.Msg, nil
	}
	if positionErr != nil {
		return nil, 0, "", storageError("read message observation watermark", positionErr)
	}
	version := source.HistoryPosition
	p := &pb.ReadPosition{
		ServerEpoch:       version.Epoch,
		AccessFingerprint: accessFingerprint(version.Epoch, uid, access.Data),
		HistoryLowerSeq:   msgpolicy.AccessHistoryLower(access.Data),
		CurrentMsgSeq:     version.MsgSeq,
		ObservedEventSeq:  version.EventSeq,
	}
	return &readSnapshot{version: version, access: access.Data, position: p, hasDeletes: source.HasDeletes}, 0, "", nil
}

func accessFingerprint(epoch string, uid int64, a *dto.Access) string {
	// Only fields that change reading rights enter this hash. Whole-group versions,
	// names, roles and sending bans do not invalidate historical coverage.
	value := fmt.Sprintf("%s:%d:%d:%d:%d:%d:%d:%d", epoch, uid, a.ConvId, a.ConvType, a.MemberUid, a.JoinVer, a.ClearSeq, a.MemberClearSeq)
	return fmt.Sprintf("%x", sha256.Sum256([]byte(fmt.Sprintf("%s:%d", value, a.MinVisibleSeq))))
}

// verifyPosition 允许同一代次内水位前进。响应和同步凭证仍使用读前位置，后续变化由增量同步消费。
func (s *historyService) verifyPosition(ctx context.Context, before query.HistoryPosition) error {
	current, err := s.dependencies.Positions.Current(ctx, before.ConvID)
	if err != nil {
		return storageError("recheck message observation watermark", err)
	}
	if current.ConvID != before.ConvID || current.Epoch != before.Epoch ||
		current.MsgSeq < before.MsgSeq || current.EventSeq < before.EventSeq {
		return status.Error(codes.Aborted, "message source changed or watermark regressed; retry request")
	}
	return nil
}

func (s *historyService) checkpoint(kind string, uid int64, convID uint64, p *pb.ReadPosition) messagesync.Checkpoint {
	return messagesync.Checkpoint{Kind: kind, UID: uid, ConvID: convID, Epoch: p.ServerEpoch, Fingerprint: p.AccessFingerprint}
}
