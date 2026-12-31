package service

import (
	"context"

	"lark/pkg/common/xmysql"
	"lark/pkg/constant"
	"lark/pkg/paysecurity"
	pb "lark/pkg/proto/pb_wallet"
)

func (s *walletService) ChangePayPassword(ctx context.Context, req *pb.ChangePayPasswordReq) (*pb.ChangePayPasswordResp, error) {
	resp := new(pb.ChangePayPasswordResp)
	if req.GetUid() <= 0 || !paysecurity.Valid(req.GetPayPassword()) {
		resp.Code = constant.WalletResultInvalid
		resp.Msg = "支付密码必须为6位数字"
		return resp, nil
	}
	proof, err := s.d.Passwords.Verify(ctx, uint64(req.Uid), req.OldPayPassword)
	if err != nil {
		if code, msg, ok := paysecurity.Rejection(err); ok {
			resp.Code, resp.Msg = code, msg
			return resp, nil
		}
		return nil, storageFailure("verify old payment password", err)
	}
	hash, err := paysecurity.Hash(req.PayPassword)
	if err != nil {
		return nil, storageFailure("hash new payment password", err)
	}
	tx, err := xmysql.BeginTx(ctx, s.d.DB)
	if err != nil {
		return nil, storageFailure("begin payment password change", err)
	}
	defer xmysql.Rollback(tx)
	current, err := s.d.Security.GetTx(ctx, tx, uint64(req.Uid))
	if err != nil {
		return nil, storageFailure("lock payment password", err)
	}
	if current.PasswordVer != proof.Version {
		resp.Code = constant.WalletResultConflict
		resp.Msg = "支付凭证已变化，请重新验证"
		return resp, nil
	}
	now, err := xmysql.NowMillis(ctx, tx)
	if err != nil {
		return nil, storageFailure("read password change time", err)
	}
	if err := s.d.Security.SetPasswordTx(ctx, tx, uint64(req.Uid), proof.Version, hash, now); err != nil {
		return nil, storageFailure("change payment password", err)
	}
	if err := xmysql.Commit(tx); err != nil {
		return nil, storageFailure("commit payment password change", err)
	}
	return resp, nil
}
