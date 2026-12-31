package service

import (
	"context"
	"fmt"

	dto "lark/pkg/proto/dto_group"
	pb "lark/pkg/proto/pb_history"
)

func (s *conversationService) messageHead(ctx context.Context, id uint64) (uint64, error) {
	response, err := s.query.History.MessageHead(ctx, &pb.MessageHeadReq{ConvId: id})
	if err != nil {
		return 0, err
	}
	if response == nil || response.Code != 0 || response.Data == nil {
		return 0, fmt.Errorf("missing committed message head response")
	}
	return response.Data.MsgSeq, nil
}
func (s *conversationService) messageSyncPosition(ctx context.Context) (*dto.ConversationSyncPosition, error) {
	response, err := s.query.History.MessageSyncPosition(ctx, &pb.MessageSyncPositionReq{})
	if err != nil {
		return nil, err
	}
	if response == nil || response.Code != 0 || response.Data == nil {
		return nil, fmt.Errorf("missing message sync position response")
	}
	return response.Data, nil
}
func (s *conversationService) messageSyncChanges(ctx context.Context, uid int64, after uint64, through uint64, revision uint64, convID uint64, owner uint64, limit int) ([]*dto.ConversationSyncChange, error) {
	response, err := s.query.History.MessageSyncChanges(ctx, &pb.MessageSyncChangesReq{Uid: uid, After: after, Through: through, Revision: revision, ConvId: convID, Owner: owner, Limit: uint32(limit)})
	if err != nil {
		return nil, err
	}
	if response == nil || response.Code != 0 {
		return nil, fmt.Errorf("missing message sync changes response")
	}
	return response.Data, nil
}
