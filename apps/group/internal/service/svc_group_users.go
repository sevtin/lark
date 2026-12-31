package service

import (
	"context"
	"errors"
	"fmt"

	"golang.org/x/sync/errgroup"

	userpb "lark/pkg/proto/pb_user"
)

// userExistenceBatchSize 限制群服务每次批量核对的账号数。
const userExistenceBatchSize = 1000

func (s *groupService) usersExist(ctx context.Context, uids []uint64) (bool, error) {
	g, ctx := errgroup.WithContext(ctx)
	g.SetLimit(8)
	missing := errors.New("user missing")
	for start := 0; start < len(uids); start += userExistenceBatchSize {
		batch := uids[start:min(start+userExistenceBatchSize, len(uids))]
		g.Go(func() error {
			resp, err := s.users.Exists(ctx, &userpb.ExistsReq{Uids: batch})
			if err != nil {
				return err
			}
			if resp == nil || resp.Code != 0 || resp.Data == nil {
				return fmt.Errorf("invalid user existence response")
			}
			if !resp.Data.AllExist {
				return missing
			}
			return nil
		})
	}

	err := g.Wait()
	if errors.Is(err, missing) {
		return false, nil
	}
	return err == nil, err
}
