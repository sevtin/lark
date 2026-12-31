package service

import (
	"context"
	"errors"

	"google.golang.org/protobuf/proto"
	"gorm.io/gorm"

	"lark/pkg/constant"
	"lark/pkg/msgpolicy"
	pb "lark/pkg/proto/pb_history"
	msg "lark/pkg/proto/pb_msg"
)

func (s *historyService) BatchGet(ctx context.Context, req *pb.BatchGetReq) (*pb.BatchGetResp, error) {
	before, code, message, err := s.readPosition(ctx, req.Uid, req.ConvId, req.ConvType, sharedPosition)
	if err != nil || code != 0 {
		return &pb.BatchGetResp{Code: code, Msg: message}, err
	}
	if before.position.AccessFingerprint != req.AccessFingerprint {
		return &pb.BatchGetResp{Code: constant.MSG_RESULT_ACCESS_CHANGED, Msg: "历史读取权限已变化"}, nil
	}
	batch, err := s.messageStates(ctx, before, uint64(req.Uid), req.ConvId, req.Seqs)
	if err != nil {
		return nil, storageError("calibrate cached message positions", err)
	}
	if err := s.verifyPosition(ctx, before.version); err != nil {
		return nil, err
	}
	return &pb.BatchGetResp{Data: &pb.BatchGetData{Position: before.position, Items: batch.items}}, nil
}

// 同一个位置可能在本页出现多次，按输入下标记录已通过可见性检查但版本过新的消息状态。
type messageStateBatch struct {
	items    []*pb.MessageState
	deferred []bool
}

func (s *historyService) messageStates(ctx context.Context, snapshot *readSnapshot, uid uint64, convID uint64, seqs []uint64) (*messageStateBatch, error) {
	// 保持输入顺序和重复位置，范围外的序号直接返回不可用，不读取正文或撤回记录。
	batch := &messageStateBatch{
		items:    make([]*pb.MessageState, len(seqs)),
		deferred: make([]bool, len(seqs)),
	}
	wanted := make([]uint64, 0, len(seqs))
	indexes := make([]int, 0, len(seqs))
	for i, seq := range seqs {
		batch.items[i] = &pb.MessageState{MsgSeq: seq, Availability: pb.MessageAvailability_MESSAGE_AVAILABILITY_UNAVAILABLE}
		if snapshot.includesSeq(seq) {
			wanted = append(wanted, seq)
			indexes = append(indexes, i)
		}
	}
	messages, err := s.visibleMessages(ctx, snapshot.access, uid, convID, wanted)
	if err != nil {
		return nil, err
	}
	for j, seq := range wanted {
		row := messages[j]
		availability := pb.MessageAvailability_MESSAGE_AVAILABILITY_VISIBLE
		if row == nil {
			row, err = s.visibleRevokedMessage(ctx, snapshot, uid, seq)
			if err != nil {
				return nil, err
			}
			if row == nil {
				continue
			}
			availability = pb.MessageAvailability_MESSAGE_AVAILABILITY_REVOKED
		}

		// 只有已获授权的状态才能延后。删除和不在白名单内的位置仍按不可用处理。
		i := indexes[j]
		if !snapshot.includesVersion(seq, row.ChangeSeq) {
			batch.deferred[i] = true
			continue
		}
		batch.items[i].Availability, batch.items[i].Message = availability, row
	}
	return batch, nil
}

// visibleRevokedMessage 按撤回前的可见范围核验原消息，只返回不含正文的撤回状态。
func (s *historyService) visibleRevokedMessage(ctx context.Context, snapshot *readSnapshot, uid uint64, seq uint64) (*msg.Message, error) {
	row, err := s.dependencies.Messages.Get(ctx, snapshot.version.ConvID, seq)
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if row.Status != msg.MsgStatus_MSG_STATUS_REVOKED {
		return nil, nil
	}

	readable := proto.Clone(row).(*msg.Message)
	readable.Status, readable.Body = msg.MsgStatus_MSG_STATUS_NORMAL, nil
	allowed, err := s.isVisible(ctx, snapshot.access, uid, readable)
	if err != nil || !allowed {
		return nil, err
	}
	readable.Status = msg.MsgStatus_MSG_STATUS_REVOKED
	return msgpolicy.ForViewer(readable, uid), nil
}
