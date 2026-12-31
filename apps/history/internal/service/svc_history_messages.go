package service

import (
	"context"
	"errors"
	"fmt"

	"golang.org/x/sync/errgroup"
	"gorm.io/gorm"

	"lark/pkg/msgpolicy"
	dto "lark/pkg/proto/dto_msg"
	msg "lark/pkg/proto/pb_msg"
)

// visibleMessages preserves candidate order and nil positions after visibility filtering.
func (s *historyService) visibleMessages(ctx context.Context, access *dto.Access, uid uint64, convID uint64, seqs []uint64) ([]*msg.Message, error) {
	messages := make([]*msg.Message, len(seqs))
	jobs, loadCtx := errgroup.WithContext(ctx)
	jobs.SetLimit(8)
	for index, seq := range seqs {
		jobs.Go(func() error {
			message, err := s.visibleMessage(loadCtx, access, uid, convID, seq)
			if err != nil {
				return fmt.Errorf("load message %d: %w", seq, err)
			}
			messages[index] = message
			return nil
		})
	}
	if err := jobs.Wait(); err != nil {
		return nil, err
	}
	return messages, nil
}

func (s *historyService) visibleMessage(ctx context.Context, a *dto.Access, uid uint64, convID uint64, seq uint64) (*msg.Message, error) {
	if !msgpolicy.InHistory(a, seq) {
		return nil, nil
	}
	m, err := s.dependencies.MessageCache.Get(ctx, convID, seq)
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if m == nil || m.ConvId != convID || m.MsgSeq != seq {
		return nil, fmt.Errorf("message projection does not match request")
	}
	ok, err := s.isVisible(ctx, a, uid, m)
	if err != nil || !ok {
		return nil, err
	}
	return msgpolicy.ForViewer(m, uid), nil
}
