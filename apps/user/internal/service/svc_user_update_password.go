package service

import (
	"context"
	"errors"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"lark/domain/repo"
	"lark/pkg/common/xmysql"
	"lark/pkg/constant"
	pb "lark/pkg/proto/pb_user"
)

func (s *userService) UpdatePassword(ctx context.Context, req *pb.UpdatePasswordReq) (*pb.UpdatePasswordResp, error) {
	tx, err := xmysql.BeginTx(ctx, s.db)
	if err != nil {
		return nil, status.Errorf(codes.Internal, "begin password update: %v", err)
	}
	defer xmysql.Rollback(tx)
	if err := s.accountRepo.LockTx(ctx, tx, req.Uid); err != nil {
		if errors.Is(err, repo.ErrNotFound) {
			return &pb.UpdatePasswordResp{Code: constant.USER_RESULT_NOT_FOUND, Msg: "要修改密码的账号不存在"}, nil
		}
		return nil, status.Errorf(codes.Internal, "lock account for password update: %v", err)
	}
	account, err := s.accountRepo.PasswordTx(ctx, tx, req.Uid)
	if err != nil {
		return nil, status.Errorf(codes.Internal, "read current password: %v", err)
	}
	if !passwordMatch(account.PasswordHash, req.OldPassword) {
		return &pb.UpdatePasswordResp{Code: constant.USER_RESULT_UNAUTHORIZED, Msg: "当前密码错误"}, nil
	}

	now := s.nowMillis()
	if err := s.accountRepo.SetPasswordTx(ctx, tx, req.Uid, req.Password, now); err != nil {
		return nil, status.Errorf(codes.Internal, "persist new password: %v", err)
	}
	if err := s.sessionCache.DeleteAll(ctx, req.Uid); err != nil {
		return nil, status.Errorf(codes.Internal, "revoke authorization after password update: %v", err)
	}
	if err := s.sessionRepo.RevokeAllTx(ctx, tx, req.Uid, now); err != nil {
		return nil, status.Errorf(codes.Internal, "revoke devices after password update: %v", err)
	}
	if err := xmysql.Commit(tx); err != nil {
		return nil, status.Errorf(codes.Internal, "commit password update: %v", err)
	}
	return &pb.UpdatePasswordResp{Msg: "成功", Data: &pb.Empty{}}, nil
}
