package service

import (
	"context"
	"errors"
	"strings"

	"golang.org/x/sync/errgroup"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"lark/domain/repo"
	"lark/pkg/constant"
	"lark/pkg/proto/dto_user"
	pb "lark/pkg/proto/pb_user"
)

func (s *userService) Detail(ctx context.Context, req *pb.DetailReq) (*pb.DetailResp, error) {
	if req.Uid <= 0 {
		return &pb.DetailResp{Code: constant.USER_RESULT_UNAUTHORIZED, Msg: "请先登录"}, nil
	}
	if req.TargetUid != 0 && req.TargetUid != req.Uid {
		return &pb.DetailResp{Code: constant.USER_RESULT_FORBIDDEN, Msg: "只能查看本人的用户详情"}, nil
	}
	profile, err := s.detail(ctx, req.Uid)
	if err != nil {
		if errors.Is(err, repo.ErrNotFound) {
			return &pb.DetailResp{Code: constant.USER_RESULT_NOT_FOUND, Msg: "本人资料不存在"}, nil
		}
		return nil, status.Errorf(codes.Internal, "query user detail: %v", err)
	}
	return &pb.DetailResp{Msg: "成功", Data: profile}, nil
}

func (s *userService) detail(ctx context.Context, uid int64) (*dto_user.UserProfile, error) {
	var accountID, countryCode, phone string
	var profile *dto_user.UserProfile
	group, ctx := errgroup.WithContext(ctx)
	group.SetLimit(2)
	group.Go(func() error {
		account, err := s.accountRepo.ProfileContact(ctx, uid)
		if err != nil {
			return err
		}
		accountID, countryCode, phone = account.AccountId, account.CountryCode, maskProfilePhone(account.Phone)
		return nil
	})
	group.Go(func() error {
		var err error
		profile, err = s.profileRepo.Get(ctx, uid)
		return err
	})
	if err := group.Wait(); err != nil {
		return nil, err
	}
	profile.AccountId = accountID
	profile.CountryCode = countryCode
	profile.Phone = phone
	return profile, nil
}

const (
	profilePhonePrefixDigits = 3
	profilePhoneSuffixDigits = 4
	profilePhoneHiddenDigits = 4
)

// 长号码通常保留前三后四位；短号码减少可见位数，避免过度暴露。
func maskProfilePhone(phone string) string {
	digits := []rune(phone)
	visibleDigits := max(0, len(digits)-profilePhoneHiddenDigits)
	suffix := min(profilePhoneSuffixDigits, visibleDigits)
	prefix := min(profilePhonePrefixDigits, visibleDigits-suffix)
	return string(digits[:prefix]) + strings.Repeat("*", len(digits)-prefix-suffix) + string(digits[len(digits)-suffix:])
}
