package service

import (
	"context"
	"fmt"

	pb "lark/pkg/proto/pb_history"
)

// msg_count 是已经抵消的公共计数。只有定向未读时基线可以为负。
func memberUnread(total, base int64) (uint64, error) {
	if total < 0 || base > total {
		return 0, errListChanged
	}
	return uint64(total) - uint64(base), nil
}

// 公共撤回已减少共享总数，但已读成员的存储基线要到下次已读推进才重算。
func storedMemberUnread(total, base int64) (uint64, error) {
	if total < 0 {
		return 0, errListChanged
	}
	if base > total {
		return 0, nil
	}
	return uint64(total) - uint64(base), nil
}

// 只有清空或入群位置越过已读水位时才需要重新定位成员基线。
func (s *conversationService) unreadCounts(ctx context.Context, uid int64, views []*conversationSource) (map[uint64]uint64, error) {
	counts := make(map[uint64]uint64, len(views))
	req := &pb.MessageCountBasesReq{Uid: uid}
	for _, v := range views {
		lower := v.historyLower()
		if max(lower, v.read.ReadSeq) >= v.head.MsgSeq {
			continue
		}
		if lower > v.read.ReadSeq {
			req.Boundaries = append(req.Boundaries, &pb.MessageCountBoundary{
				ConvId: v.info.ConvId, Lower: lower, High: v.head.MsgSeq, TotalMsgCount: v.head.TotalMsgCount,
			})
			continue
		}
		count, err := storedMemberUnread(v.head.TotalMsgCount, v.read.MsgCount)
		if err != nil {
			return nil, err
		}
		counts[v.info.ConvId] = count
	}
	if len(req.Boundaries) == 0 {
		return counts, nil
	}
	resp, err := s.query.History.MessageCountBases(ctx, req)
	if err != nil {
		return nil, err
	}
	if resp.GetCode() != 0 || len(resp.GetData()) != len(req.Boundaries) {
		return nil, fmt.Errorf("invalid member count bases")
	}
	for i, b := range req.Boundaries {
		count, err := memberUnread(b.TotalMsgCount, resp.Data[i])
		if err != nil {
			return nil, err
		}
		counts[b.ConvId] = count
	}
	return counts, nil
}
