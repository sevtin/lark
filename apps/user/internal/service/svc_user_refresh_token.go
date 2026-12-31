package service

import (
	"context"
	"crypto/subtle"
	"errors"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"lark/domain/po"
	"lark/domain/repo"
	"lark/pkg/common/xjwt"
	"lark/pkg/common/xmysql"
	"lark/pkg/constant"
	pb "lark/pkg/proto/pb_user"
)

func (s *userService) RefreshToken(ctx context.Context, req *pb.RefreshTokenReq) (*pb.RefreshTokenResp, error) {
	hash := xjwt.Hash(req.RefreshToken)
	found, err := s.sessionRepo.FindRefresh(ctx, hash, s.nowMillis())
	if err != nil {
		if errors.Is(err, repo.ErrNotFound) {
			return &pb.RefreshTokenResp{Code: constant.USER_RESULT_UNAUTHORIZED, Msg: "刷新令牌无效或已过期"}, nil
		}
		return nil, status.Errorf(codes.Internal, "find refresh session: %v", err)
	}
	tx, err := xmysql.BeginTx(ctx, s.db)
	if err != nil {
		return nil, status.Errorf(codes.Internal, "begin token refresh: %v", err)
	}
	defer xmysql.Rollback(tx)
	if err := s.accountRepo.LockTx(ctx, tx, found.Uid); err != nil {
		if errors.Is(err, repo.ErrNotFound) {
			return &pb.RefreshTokenResp{Code: constant.USER_RESULT_UNAUTHORIZED, Msg: "登录账号已不可用"}, nil
		}
		return nil, status.Errorf(codes.Internal, "lock refresh account: %v", err)
	}
	account, err := s.accountRepo.StateTx(ctx, tx, found.Uid)
	if err != nil {
		return nil, status.Errorf(codes.Internal, "read refresh account status: %v", err)
	}
	if account.UserStatus != 0 {
		return &pb.RefreshTokenResp{Code: constant.USER_RESULT_UNAUTHORIZED, Msg: "当前账号无法刷新登录凭证"}, nil
	}
	state, err := s.sessionRepo.RefreshStateTx(ctx, tx, found.Uid, found.SessionId)
	if err != nil {
		if errors.Is(err, repo.ErrNotFound) {
			return &pb.RefreshTokenResp{Code: constant.USER_RESULT_UNAUTHORIZED, Msg: "登录会话已失效"}, nil
		}
		return nil, status.Errorf(codes.Internal, "read refresh token state: %v", err)
	}
	now := s.nowMillis()
	if state.RefreshTokenHash == nil ||
		subtle.ConstantTimeCompare([]byte(*state.RefreshTokenHash), []byte(hash)) != 1 ||
		state.TokenVer != found.TokenVer || state.RevokedTs != 0 ||
		state.DeletedTs != 0 || state.ExpiresTs <= now {
		return &pb.RefreshTokenResp{Code: constant.USER_RESULT_UNAUTHORIZED, Msg: "刷新令牌已过期或已使用"}, nil
	}
	session := &po.UserSession{
		UID:       found.Uid,
		SessionID: found.SessionId,
		Platform:  state.Platform,
		TokenVer:  state.TokenVer + 1,
		ActiveTs:  now,
		UpdatedTs: now,
	}
	data, err := s.issue(session)
	if err != nil {
		return nil, status.Errorf(codes.Internal, "issue rotated tokens: %v", err)
	}
	if err := s.sessionRepo.RefreshTx(ctx, tx, session); err != nil {
		return nil, status.Errorf(codes.Internal, "persist rotated tokens: %v", err)
	}
	if err := s.sessionCache.Save(ctx, session); err != nil {
		return nil, status.Errorf(codes.Internal, "publish rotated session: %v", err)
	}
	if err := xmysql.Commit(tx); err != nil {
		return nil, status.Errorf(codes.Internal, "commit token refresh: %v", err)
	}
	return &pb.RefreshTokenResp{Msg: "成功", Data: data}, nil
}
