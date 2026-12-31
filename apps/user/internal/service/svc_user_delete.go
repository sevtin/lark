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

func (s *userService) Delete(ctx context.Context, req *pb.DeleteReq) (*pb.DeleteResp, error) {
	tx, err := xmysql.BeginTx(ctx, s.db)
	if err != nil {
		return nil, status.Errorf(codes.Internal, "begin account deletion: %v", err)
	}
	defer xmysql.Rollback(tx)
	if err := s.accountRepo.LockTx(ctx, tx, req.Uid); err != nil {
		if errors.Is(err, repo.ErrNotFound) {
			return &pb.DeleteResp{Code: constant.USER_RESULT_NOT_FOUND, Msg: "要注销的账号不存在"}, nil
		}
		return nil, status.Errorf(codes.Internal, "lock account for deletion: %v", err)
	}
	account, err := s.accountRepo.PasswordTx(ctx, tx, req.Uid)
	if err != nil {
		return nil, status.Errorf(codes.Internal, "read password before account deletion: %v", err)
	}
	if !passwordMatch(account.PasswordHash, req.Password) {
		return &pb.DeleteResp{Code: constant.USER_RESULT_UNAUTHORIZED, Msg: "注销账号的密码错误"}, nil
	}
	ticket, err := s.invalidateSender(ctx, req.Uid)
	if err != nil {
		return nil, err
	}
	defer s.scheduleSenderDelete(ticket)
	now := s.nowMillis()
	if err := s.accountRepo.DeleteTx(ctx, tx, req.Uid, now); err != nil {
		return nil, status.Errorf(codes.Internal, "delete user account: %v", err)
	}
	if err := s.profileRepo.DeleteTx(ctx, tx, req.Uid, now); err != nil {
		return nil, status.Errorf(codes.Internal, "delete user profile: %v", err)
	}
	if err := s.configRepo.DeleteTx(ctx, tx, req.Uid, now); err != nil {
		return nil, status.Errorf(codes.Internal, "delete user config: %v", err)
	}
	if err := s.sessionCache.DeleteAll(ctx, req.Uid); err != nil {
		return nil, status.Errorf(codes.Internal, "revoke authorization for deleted account: %v", err)
	}
	if err := s.sessionRepo.RevokeAllTx(ctx, tx, req.Uid, now); err != nil {
		return nil, status.Errorf(codes.Internal, "revoke deleted account devices: %v", err)
	}
	if err := xmysql.Commit(tx); err != nil {
		return nil, status.Errorf(codes.Internal, "commit account deletion: %v", err)
	}
	return &pb.DeleteResp{Msg: "成功", Data: &pb.Empty{}}, nil
}
