package service

import (
	"context"
	"errors"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"lark/domain/cache"
	"lark/domain/repo"
	"lark/pkg/common/xmysql"
	"lark/pkg/constant"
	pb "lark/pkg/proto/pb_user"
)

func (s *userService) ResetPassword(ctx context.Context, req *pb.ResetPasswordReq) (*pb.ResetPasswordResp, error) {
	if err := s.codeCache.Consume(ctx, req.CountryCode, req.Phone, "reset_password", req.Code); err != nil {
		if errors.Is(err, cache.ErrCode) {
			return &pb.ResetPasswordResp{Code: constant.USER_RESULT_INVALID_ARGUMENT, Msg: "重置密码验证码无效或已过期"}, nil
		}
		return nil, status.Errorf(codes.Internal, "verify password reset code: %v", err)
	}

	account, err := s.accountRepo.Find(ctx, req.CountryCode, req.Phone, "")
	if err != nil {
		if errors.Is(err, repo.ErrNotFound) {
			return &pb.ResetPasswordResp{Code: constant.USER_RESULT_NOT_FOUND, Msg: "手机号尚未注册"}, nil
		}
		return nil, status.Errorf(codes.Internal, "find password reset account: %v", err)
	}
	tx, err := xmysql.BeginTx(ctx, s.db)
	if err != nil {
		return nil, status.Errorf(codes.Internal, "begin password reset: %v", err)
	}
	defer xmysql.Rollback(tx)
	if err := s.accountRepo.LockTx(ctx, tx, account.Uid); err != nil {
		if errors.Is(err, repo.ErrNotFound) {
			return &pb.ResetPasswordResp{Code: constant.USER_RESULT_NOT_FOUND, Msg: "重置密码的账号不存在"}, nil
		}
		return nil, status.Errorf(codes.Internal, "lock password reset account: %v", err)
	}
	state, err := s.accountRepo.StateTx(ctx, tx, account.Uid)
	if err != nil {
		return nil, status.Errorf(codes.Internal, "read password reset account status: %v", err)
	}
	if state.UserStatus != 0 {
		return &pb.ResetPasswordResp{Code: constant.USER_RESULT_UNAUTHORIZED, Msg: "当前账号无法重置密码"}, nil
	}
	now := s.nowMillis()
	if err := s.accountRepo.SetPasswordTx(ctx, tx, account.Uid, req.Password, now); err != nil {
		return nil, status.Errorf(codes.Internal, "persist reset password: %v", err)
	}
	if err := s.sessionCache.DeleteAll(ctx, account.Uid); err != nil {
		return nil, status.Errorf(codes.Internal, "revoke authorization after password reset: %v", err)
	}
	if err := s.sessionRepo.RevokeAllTx(ctx, tx, account.Uid, now); err != nil {
		return nil, status.Errorf(codes.Internal, "revoke devices after password reset: %v", err)
	}
	if err := xmysql.Commit(tx); err != nil {
		return nil, status.Errorf(codes.Internal, "commit password reset: %v", err)
	}
	return &pb.ResetPasswordResp{Msg: "成功", Data: &pb.Empty{}}, nil
}
