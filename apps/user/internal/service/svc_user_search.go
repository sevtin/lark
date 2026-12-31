package service

import (
	"context"
	"errors"
	"fmt"

	"golang.org/x/sync/errgroup"
	"gorm.io/gorm"
	"lark/pkg/proto/dto_user"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"lark/domain/repo"
	"lark/pkg/constant"
	pb "lark/pkg/proto/pb_user"
)

func (s *userService) Search(ctx context.Context, req *pb.SearchReq) (*pb.SearchResp, error) {
	if req.Uid <= 0 {
		return &pb.SearchResp{Code: constant.USER_RESULT_UNAUTHORIZED, Msg: "请先登录"}, nil
	}
	if !validAccountLookup(req.CountryCode, req.Phone, req.AccountId) {
		return &pb.SearchResp{Code: constant.USER_RESULT_INVALID_ARGUMENT, Msg: "请提供国家码和手机号，或提供账号ID"}, nil
	}
	account, err := s.accountRepo.Find(ctx, req.CountryCode, req.Phone, req.AccountId)
	if err != nil {
		if errors.Is(err, repo.ErrNotFound) {
			return &pb.SearchResp{Code: constant.USER_RESULT_NOT_FOUND, Msg: "未找到匹配用户"}, nil
		}
		return nil, status.Errorf(codes.Internal, "search user identity: %v", err)
	}
	policy, err := s.configRepo.SearchPolicy(ctx, account.Uid)
	if err != nil {
		if errors.Is(err, repo.ErrNotFound) {
			return &pb.SearchResp{Code: constant.USER_RESULT_NOT_FOUND, Msg: "未找到匹配用户"}, nil
		}
		return nil, status.Errorf(codes.Internal, "query user search policy: %v", err)
	}
	if (req.AccountId != "" && !policy.AllowAccountIdSearch) || (req.Phone != "" && !policy.AllowPhoneSearch) {
		return &pb.SearchResp{Code: constant.USER_RESULT_NOT_FOUND, Msg: "未找到匹配用户"}, nil
	}

	var profile *dto_user.PublicProfile
	var accountID string
	var isFriend, blocked, blockedBy bool
	jobs, loadCtx := errgroup.WithContext(ctx)
	jobs.SetLimit(5)
	jobs.Go(func() error {
		var err error
		profile, err = s.profileRepo.GetPublic(loadCtx, account.Uid)
		if err != nil {
			return fmt.Errorf("read search public profile: %w", err)
		}
		return nil
	})
	jobs.Go(func() error {
		identity, err := s.accountRepo.Identity(loadCtx, account.Uid)
		if err != nil {
			return fmt.Errorf("read search public identity: %w", err)
		}
		accountID = identity.AccountId
		return nil
	})
	jobs.Go(func() error {
		var err error
		isFriend, err = s.friends.IsActive(loadCtx, uint64(req.Uid), uint64(account.Uid))
		if err != nil {
			return fmt.Errorf("read search friendship: %w", err)
		}
		return nil
	})
	jobs.Go(func() error {
		row, err := s.blocks.Get(loadCtx, uint64(req.Uid), uint64(account.Uid))
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil
		}
		if err != nil {
			return fmt.Errorf("read search outgoing blacklist: %w", err)
		}
		blocked = row.DeletedTs == 0
		return nil
	})
	jobs.Go(func() error {
		row, err := s.blocks.Get(loadCtx, uint64(account.Uid), uint64(req.Uid))
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil
		}
		if err != nil {
			return fmt.Errorf("read search incoming blacklist: %w", err)
		}
		blockedBy = row.DeletedTs == 0
		return nil
	})
	if err := jobs.Wait(); err != nil {
		if errors.Is(err, repo.ErrNotFound) {
			return &pb.SearchResp{Code: constant.USER_RESULT_NOT_FOUND, Msg: "未找到匹配用户"}, nil
		}
		return nil, status.Errorf(codes.Internal, "query matching public profile: %v", err)
	}
	return &pb.SearchResp{Msg: "成功", Data: &dto_user.SearchResult{
		Uid: profile.Uid, AccountId: accountID, Nickname: profile.Nickname, Bio: profile.Bio, Gender: profile.Gender,
		BirthDate: profile.BirthDate, CityId: profile.CityId, AvatarSmall: profile.AvatarSmall,
		IsFriend: isFriend, Blocked: blocked, BlockedBy: blockedBy,
	}}, nil
}
