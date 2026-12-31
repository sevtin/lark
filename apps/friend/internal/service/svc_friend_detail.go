package service

import (
	"context"
	"errors"
	"fmt"

	"golang.org/x/sync/errgroup"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"gorm.io/gorm"

	"lark/domain/repo"
	"lark/pkg/constant"
	pb "lark/pkg/proto/pb_friend"
)

func (s *friendService) loadDetail(ctx context.Context, req *pb.DetailReq) (*pb.DetailResp, error) {
	if req.Uid <= 0 {
		return &pb.DetailResp{Code: constant.FRIEND_RESULT_FORBIDDEN, Msg: "缺少可信用户身份"}, nil
	}
	row, err := s.friends.ProfileAccess(ctx, uint64(req.Uid), req.TargetUid)
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return &pb.DetailResp{Code: constant.FRIEND_RESULT_NOT_FOUND, Msg: "好友不存在"}, nil
	}
	if err != nil {
		return nil, status.Errorf(codes.Internal, "read owned friend detail: %v", err)
	}
	jobs, loadCtx := errgroup.WithContext(ctx)
	jobs.SetLimit(4)
	jobs.Go(func() error {
		var err error
		row.Profile, err = s.profiles.GetPublic(loadCtx, int64(req.TargetUid))
		if err != nil {
			return fmt.Errorf("read friend public profile: %w", err)
		}
		return nil
	})
	var accountID string
	jobs.Go(func() error {
		account, err := s.accounts.Identity(loadCtx, int64(req.TargetUid))
		if err != nil {
			return fmt.Errorf("read friend public account: %w", err)
		}
		accountID = account.AccountId
		return nil
	})
	jobs.Go(func() error {
		block, err := s.blocks.Get(loadCtx, uint64(req.Uid), req.TargetUid)
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil
		}
		if err != nil {
			return fmt.Errorf("read friend outgoing blacklist: %w", err)
		}
		row.Blocked = block.DeletedTs == 0
		return nil
	})
	jobs.Go(func() error {
		block, err := s.blocks.Get(loadCtx, req.TargetUid, uint64(req.Uid))
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil
		}
		if err != nil {
			return fmt.Errorf("read friend incoming blacklist: %w", err)
		}
		row.BlockedBy = block.DeletedTs == 0
		return nil
	})
	if err := jobs.Wait(); err != nil {
		if errors.Is(err, repo.ErrNotFound) {
			return &pb.DetailResp{Code: constant.FRIEND_RESULT_NOT_FOUND, Msg: "好友资料不存在"}, nil
		}
		return nil, status.Errorf(codes.Internal, "read friend profile and blacklist: %v", err)
	}
	row.Profile.AccountId = accountID
	return &pb.DetailResp{Data: row}, nil
}

// Detail 不使用普通查询缓存授权；本人当前有效好友（包括本人拉黑的好友）可以读取公开详情。
func (s *friendService) Detail(ctx context.Context, req *pb.DetailReq) (*pb.DetailResp, error) {
	return s.loadDetail(ctx, req)
}
