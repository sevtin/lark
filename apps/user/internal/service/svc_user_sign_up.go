package service

import (
	"context"
	"errors"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"lark/domain/cache"
	"lark/domain/po"
	"lark/domain/repo"
	"lark/pkg/common/xmysql"
	"lark/pkg/common/xsnowflake"
	"lark/pkg/constant"
	pb "lark/pkg/proto/pb_user"
)

func (s *userService) SignUp(ctx context.Context, req *pb.SignUpReq) (*pb.SignUpResp, error) {
	if err := s.codeCache.Consume(ctx, req.CountryCode, req.Phone, "sign_up", req.Code); err != nil {
		if errors.Is(err, cache.ErrCode) {
			return &pb.SignUpResp{Code: constant.USER_RESULT_INVALID_ARGUMENT, Msg: "注册验证码无效或已过期"}, nil
		}
		return nil, status.Errorf(codes.Internal, "verify registration code: %v", err)
	}

	now := s.nowMillis()
	account := &po.UserAccount{
		PasswordHash: req.Password,
		DeviceID:     req.DeviceId,
		CountryCode:  req.CountryCode,
		Phone:        &req.Phone,
		RegPlatform:  req.Platform,
		CreatedTs:    now,
		UpdatedTs:    now,
	}
	tx, err := xmysql.BeginTx(ctx, s.db)
	if err != nil {
		return nil, status.Errorf(codes.Internal, "begin registration: %v", err)
	}
	defer xmysql.Rollback(tx)
	if err := s.accountRepo.CreateTx(ctx, tx, account); err != nil {
		if errors.Is(err, repo.ErrConflict) {
			return &pb.SignUpResp{Code: constant.USER_RESULT_CONFLICT, Msg: "手机号已注册"}, nil
		}
		return nil, status.Errorf(codes.Internal, "create registered account: %v", err)
	}
	uid := account.UID
	profile := &po.UserProfile{UID: uid, Nickname: req.Nickname, CreatedTs: now, UpdatedTs: now}
	cfg := &po.UserConfig{
		ConfigID:             xsnowflake.NewSnowflakeID(),
		UID:                  uid,
		FriendPolicy:         constant.FriendPolicyApproval,
		AllowPhoneSearch:     true,
		AllowAccountIDSearch: true,
		NotifyEnabled:        true,
		NotifyPreview:        true,
		CreatedTs:            now,
		UpdatedTs:            now,
	}
	session := s.newSession(uid, req.DeviceId, req.Platform, req.DeviceName, req.AppVer, req.ClientIp)
	data, err := s.issue(session)
	if err != nil {
		return nil, status.Errorf(codes.Internal, "issue registration tokens: %v", err)
	}
	if err := s.profileRepo.CreateTx(ctx, tx, profile); err != nil {
		return nil, status.Errorf(codes.Internal, "create registered profile: %v", err)
	}
	if err := s.configRepo.CreateTx(ctx, tx, cfg); err != nil {
		return nil, status.Errorf(codes.Internal, "create initial user config: %v", err)
	}
	if err := s.sessionRepo.CreateTx(ctx, tx, session); err != nil {
		return nil, status.Errorf(codes.Internal, "create registration session: %v", err)
	}
	if err := s.walletRepo.CreateTx(ctx, tx, &po.Wallet{
		WalletID: uint64(xsnowflake.NewSnowflakeID()),
		UID:      uint64(uid), AssetType: constant.WalletAssetCurrency,
		Currency: constant.WalletCurrency, Status: constant.WalletNormal,
		CreatedTs: uint64(now), UpdatedTs: uint64(now),
	}); err != nil {
		return nil, status.Errorf(codes.Internal, "create registered wallet: %v", err)
	}
	if err := s.walletSecurityRepo.CreateTx(ctx, tx, &po.WalletSecurity{
		UID: uint64(uid), CreatedTs: uint64(now), UpdatedTs: uint64(now),
	}); err != nil {
		return nil, status.Errorf(codes.Internal, "create registered payment security: %v", err)
	}
	if err := s.sessionCache.Save(ctx, session); err != nil {
		return nil, status.Errorf(codes.Internal, "publish registration session: %v", err)
	}
	if err := xmysql.Commit(tx); err != nil {
		return nil, status.Errorf(codes.Internal, "commit registration: %v", err)
	}
	return &pb.SignUpResp{Msg: "成功", Data: data}, nil
}
