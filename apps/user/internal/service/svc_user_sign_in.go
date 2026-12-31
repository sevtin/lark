package service

import (
	"context"
	"errors"
	"time"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"lark/domain/cache"
	"lark/domain/repo"
	"lark/pkg/common/xmysql"
	"lark/pkg/constant"
	pb "lark/pkg/proto/pb_user"
)

const (
	// loginIPAttemptsPerMinute 限制同一 IP 每分钟可发起的登录尝试次数。
	loginIPAttemptsPerMinute = 120
	// loginAccountAttemptsPerMinute 限制同一账号每分钟可发起的登录尝试次数。
	loginAccountAttemptsPerMinute = 10
)

func (s *userService) SignIn(ctx context.Context, req *pb.SignInReq) (*pb.SignInResp, error) {
	if !validAccountLookup(req.CountryCode, req.Phone, req.AccountId) {
		return &pb.SignInResp{Code: constant.USER_RESULT_INVALID_ARGUMENT, Msg: "请提供国家码和手机号，或提供账号ID"}, nil
	}
	if err := s.codeCache.Allow(ctx, "login:ip:"+req.ClientIp, loginIPAttemptsPerMinute, time.Minute); err != nil {
		if errors.Is(err, cache.ErrRateLimit) {
			return &pb.SignInResp{Code: constant.USER_RESULT_TOO_MANY_REQUESTS, Msg: "当前IP登录请求过于频繁，请稍后再试"}, nil
		}
		return nil, status.Errorf(codes.Internal, "check login IP limit: %v", err)
	}
	identity := req.AccountId + ":" + req.CountryCode + ":" + req.Phone
	if err := s.codeCache.Allow(ctx, "login:identity:"+identity, loginAccountAttemptsPerMinute, time.Minute); err != nil {
		if errors.Is(err, cache.ErrRateLimit) {
			return &pb.SignInResp{Code: constant.USER_RESULT_TOO_MANY_REQUESTS, Msg: "当前账号登录尝试过于频繁，请稍后再试"}, nil
		}
		return nil, status.Errorf(codes.Internal, "check account login limit: %v", err)
	}
	account, err := s.accountRepo.Find(ctx, req.CountryCode, req.Phone, req.AccountId)
	if err != nil {
		if errors.Is(err, repo.ErrNotFound) {
			return &pb.SignInResp{Code: constant.USER_RESULT_UNAUTHORIZED, Msg: "账号或密码错误"}, nil
		}
		return nil, status.Errorf(codes.Internal, "find login account: %v", err)
	}
	tx, err := xmysql.BeginTx(ctx, s.db)
	if err != nil {
		return nil, status.Errorf(codes.Internal, "begin sign in: %v", err)
	}
	defer xmysql.Rollback(tx)
	if err := s.accountRepo.LockTx(ctx, tx, account.Uid); err != nil {
		if errors.Is(err, repo.ErrNotFound) {
			return &pb.SignInResp{Code: constant.USER_RESULT_UNAUTHORIZED, Msg: "登录账号已不可用"}, nil
		}
		return nil, status.Errorf(codes.Internal, "lock login account: %v", err)
	}
	credential, err := s.accountRepo.CredentialTx(ctx, tx, account.Uid)
	if err != nil {
		return nil, status.Errorf(codes.Internal, "read login credentials: %v", err)
	}
	if credential.UserStatus != 0 || !passwordMatch(credential.PasswordHash, req.Password) {
		return &pb.SignInResp{Code: constant.USER_RESULT_UNAUTHORIZED, Msg: "账号或密码错误"}, nil
	}
	existing, err := s.sessionRepo.DeviceTx(ctx, tx, account.Uid, req.Platform, req.DeviceId)
	isNew := errors.Is(err, repo.ErrNotFound)
	if err != nil && !isNew {
		return nil, status.Errorf(codes.Internal, "read login device: %v", err)
	}
	session := s.newSession(account.Uid, req.DeviceId, req.Platform, req.DeviceName, req.AppVer, req.ClientIp)
	if !isNew {
		session.SessionID = existing.SessionId
		session.TokenVer = existing.TokenVer + 1
	}
	data, err := s.issue(session)
	if err != nil {
		return nil, status.Errorf(codes.Internal, "issue login tokens: %v", err)
	}
	if isNew {
		if err := s.sessionRepo.CreateTx(ctx, tx, session); err != nil {
			return nil, status.Errorf(codes.Internal, "create login device: %v", err)
		}
	} else {
		if err := s.sessionRepo.UpdateLoginTx(ctx, tx, session); err != nil {
			return nil, status.Errorf(codes.Internal, "restore login device: %v", err)
		}
	}
	if err := s.sessionCache.Save(ctx, session); err != nil {
		return nil, status.Errorf(codes.Internal, "publish login session: %v", err)
	}
	if err := xmysql.Commit(tx); err != nil {
		return nil, status.Errorf(codes.Internal, "commit sign in: %v", err)
	}
	return &pb.SignInResp{Msg: "成功", Data: data}, nil
}
