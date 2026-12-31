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

func (s *userService) RemoveDevice(ctx context.Context, req *pb.RemoveDeviceReq) (*pb.RemoveDeviceResp, error) {
	tx, err := xmysql.BeginTx(ctx, s.db)
	if err != nil {
		return nil, status.Errorf(codes.Internal, "begin device removal: %v", err)
	}
	defer xmysql.Rollback(tx)
	if err := s.accountRepo.LockTx(ctx, tx, req.Uid); err != nil {
		if errors.Is(err, repo.ErrNotFound) {
			return &pb.RemoveDeviceResp{Code: constant.USER_RESULT_NOT_FOUND, Msg: "登录账号不存在"}, nil
		}
		return nil, status.Errorf(codes.Internal, "lock account for device removal: %v", err)
	}
	if err := s.sessionRepo.RevokeTx(ctx, tx, req.Uid, req.SessionId, s.nowMillis(), true); err != nil {
		if errors.Is(err, repo.ErrNotFound) {
			return &pb.RemoveDeviceResp{Code: constant.USER_RESULT_NOT_FOUND, Msg: "设备不属于当前账号"}, nil
		}
		return nil, status.Errorf(codes.Internal, "revoke session for device removal: %v", err)
	}
	if err := s.sessionCache.Delete(ctx, req.Uid, req.SessionId); err != nil {
		return nil, status.Errorf(codes.Internal, "revoke Redis authorization for device removal: %v", err)
	}
	if err := xmysql.Commit(tx); err != nil {
		return nil, status.Errorf(codes.Internal, "commit device removal: %v", err)
	}
	return &pb.RemoveDeviceResp{Msg: "成功", Data: &pb.Empty{}}, nil
}
