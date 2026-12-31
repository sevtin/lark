package cache

import (
	"context"

	dto "lark/pkg/proto/dto_msg"
)

func (c *historyWindowCache) queryPage(ctx context.Context, epoch string, convID uint64, cursor uint64, lower uint64, forward bool, limit int) (*HistoryCandidates, error) {
	items, err := c.messages.HistoryMetadata(ctx, convID, cursor, lower, forward, limit+1)
	if err != nil {
		return nil, err
	}
	more := len(items) > limit
	if more {
		items = items[:limit]
	}
	return &HistoryCandidates{Epoch: epoch, Items: items, More: more}, nil
}

func (w historyWindow) page(epoch string, cursor uint64, lower uint64, forward bool, limit int) (*HistoryCandidates, bool) {
	incomplete := !w.Complete && len(w.Items) > 0 && w.Items[len(w.Items)-1].MsgSeq > lower
	if incomplete && (cursor == 0 && forward || cursor > 0 && cursor <= w.Items[len(w.Items)-1].MsgSeq) {
		return nil, false
	}
	p := &HistoryCandidates{Epoch: epoch, Items: make([]*dto.ListMessage, 0, min(limit, len(w.Items))), More: !forward && incomplete}
	appendRow := func(row *dto.ListMessage) bool {
		if row.MsgSeq <= lower {
			return forward
		}
		if cursor > 0 && (forward && row.MsgSeq <= cursor || !forward && row.MsgSeq >= cursor) {
			return true
		}
		if len(p.Items) == limit {
			p.More = true
			return false
		}
		p.Items = append(p.Items, copyMetadata(row))
		return true
	}
	if forward {
		for i := len(w.Items) - 1; i >= 0; i-- {
			if !appendRow(w.Items[i]) {
				break
			}
		}
	} else {
		end := len(w.Items)
		// Retain one known continuation probe for an incomplete shared window.
		if incomplete {
			end--
		}
		for _, row := range w.Items[:end] {
			if !appendRow(row) {
				break
			}
		}
	}
	if len(p.Items) == 0 && p.More {
		return nil, false
	}
	return p, true
}

// Copy only projection fields; never copy protobuf's internal mutable message state.
func copyMetadata(row *dto.ListMessage) *dto.ListMessage {
	return &dto.ListMessage{
		ConvId:          row.ConvId,
		MsgSeq:          row.MsgSeq,
		SenderUid:       row.SenderUid,
		VisibilityScope: row.VisibilityScope,
		UnreadMode:      row.UnreadMode,
		Status:          row.Status,
		SrvTs:           row.SrvTs,
		MsgType:         row.MsgType,
		RefSeq:          row.RefSeq,
		ChangeSeq:       row.ChangeSeq,
	}
}
