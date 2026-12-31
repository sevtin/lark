package service

import (
	"context"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"lark/pkg/constant"
	"lark/pkg/msgpolicy"
	dto "lark/pkg/proto/dto_msg"
	pb "lark/pkg/proto/pb_history"
)

func (s *MessageQueryService) MessageMetadataBatch(ctx context.Context, req *pb.MessageMetadataBatchReq) (*pb.MessageMetadataBatchResp, error) {
	if req == nil || req.Uid <= 0 || len(req.Targets) > messageMetadataPageSize {
		return nil, status.Error(codes.InvalidArgument, "invalid batch metadata query")
	}
	positions := make([]*dto.MessagePosition, 0)
	targets := make(map[uint64]*pb.MessageMetadataTarget, len(req.Targets))
	data := make([]*pb.MessageMetadataEntry, 0)
	byID := make(map[uint64]*pb.MessageMetadataData, len(req.Targets))
	for _, target := range req.Targets {
		if target == nil || target.ConvId == 0 || target.ConvType < constant.ConversationTypePrivate || target.ConvType > constant.ConversationTypeChannel ||
			targets[target.ConvId] != nil || len(target.Seqs) == 0 || len(positions)+len(target.Seqs) > messageMetadataPageSize {
			return nil, status.Error(codes.InvalidArgument, "invalid batch metadata target")
		}
		targets[target.ConvId] = target
		seen := make(map[uint64]bool, len(target.Seqs))
		for _, seq := range target.Seqs {
			if seq <= target.Lower || seq > target.High || seen[seq] {
				return nil, status.Error(codes.InvalidArgument, "metadata candidate outside bounds or repeated")
			}
			seen[seq] = true
			positions = append(positions, &dto.MessagePosition{ConvId: target.ConvId, MsgSeq: seq})
		}
		entry := &pb.MessageMetadataData{}
		byID[target.ConvId] = entry
		data = append(data, &pb.MessageMetadataEntry{ConvId: target.ConvId, Data: entry})
	}
	if len(positions) == 0 {
		return &pb.MessageMetadataBatchResp{Data: data}, nil
	}
	rows, err := s.dependencies.Previews.Candidates(ctx, uint64(req.Uid), positions)
	if err != nil {
		return nil, storageError("read batch message metadata", err)
	}
	for _, candidate := range rows {
		row := &candidate.Message
		entry := byID[row.ConvId]
		entry.Items = append(entry.Items, row)
		if candidate.Deleted {
			entry.DeletedSeqs = append(entry.DeletedSeqs, row.MsgSeq)
		}
		if candidate.RefDeleted {
			entry.DeletedSeqs = append(entry.DeletedSeqs, row.RefSeq)
		}
		if candidate.UnreadTarget != nil && (msgpolicy.RequiresAudience(targets[row.ConvId].ConvType, row.VisibilityScope) || row.UnreadMode == msgpolicy.UnreadSelectedVisible) {
			entry.Audiences = append(entry.Audiences, &dto.ListAudience{
				ConvId: row.ConvId, MsgSeq: row.MsgSeq, IsUnreadTarget: *candidate.UnreadTarget,
			})
		}
	}
	return &pb.MessageMetadataBatchResp{Data: data}, nil
}
