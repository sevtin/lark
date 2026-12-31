package convaccess

import (
	"context"
	"fmt"

	"golang.org/x/sync/errgroup"

	"lark/pkg/msgforward"
	dto "lark/pkg/proto/dto_msg"
	friend "lark/pkg/proto/pb_friend"
	group "lark/pkg/proto/pb_group"
)

// BatchSendAccess 每种类型至多一次RPC，返回缺项表示当前无访问权限。
func (s *Router) BatchSendAccess(ctx context.Context, uid int64, targets []msgforward.Target) (map[uint64]*dto.Access, error) {
	if uid <= 0 || len(targets) == 0 || len(targets) > msgforward.BatchSize {
		return nil, fmt.Errorf("invalid batch access identity or size")
	}
	groups := make([][]uint64, 4)
	for _, t := range targets {
		if t.ConvID == 0 || t.ConvType < 1 || t.ConvType > 3 {
			return nil, fmt.Errorf("invalid target identity")
		}
		groups[t.ConvType] = append(groups[t.ConvType], t.ConvID)
	}
	results := make([][]*dto.Access, 4)
	jobs, queryCtx := errgroup.WithContext(ctx)
	for typ := uint32(1); typ <= 3; typ++ {
		if len(groups[typ]) == 0 {
			continue
		}
		jobs.Go(func() error {
			var items []*dto.Access
			switch typ {
			case 1:
				resp, err := s.friends.BatchAccess(queryCtx, &friend.BatchAccessReq{Uid: uid, ConvType: typ, ConvIds: groups[typ]})
				if err != nil {
					return err
				}
				if resp == nil || resp.Code != 0 {
					return fmt.Errorf("friend batch access missing or rejected response")
				}
				items = resp.Data
			case 2, 3:
				resp, err := s.groups.BatchAccess(queryCtx, &group.BatchAccessReq{Uid: uid, ConvType: typ, ConvIds: groups[typ]})
				if err != nil {
					return err
				}
				if resp == nil || resp.Code != 0 {
					return fmt.Errorf("group batch access missing or rejected response")
				}
				items = resp.Data
			}
			allowed := make(map[uint64]bool, len(groups[typ]))
			for _, id := range groups[typ] {
				allowed[id] = true
			}
			seen := make(map[uint64]bool, len(items))
			for _, a := range items {
				if a == nil || !allowed[a.ConvId] || a.ConvType != typ || a.MemberUid != uint64(uid) || seen[a.ConvId] {
					return fmt.Errorf("batch access response identity mismatch")
				}
				seen[a.ConvId] = true
			}
			results[typ] = items
			return nil
		})
	}
	if err := jobs.Wait(); err != nil {
		return nil, err
	}
	merged := make(map[uint64]*dto.Access, len(targets))
	for _, items := range results {
		for _, a := range items {
			merged[a.ConvId] = a
		}
	}
	return merged, nil
}
