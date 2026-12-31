package service

import (
	"context"
	"errors"

	"gorm.io/gorm"

	"lark/pkg/common/xmysql"
	"lark/pkg/constant"
	"lark/pkg/paysecurity"
	pb "lark/pkg/proto/pb_wallet"
)

func (s *walletService) SetPayPassword(ctx context.Context, req *pb.SetPayPasswordReq) (*pb.SetPayPasswordResp, error) {
	resp := new(pb.SetPayPasswordResp)
	if req.GetUid() <= 0 || !paysecurity.Valid(req.GetPayPassword()) {
		resp.Code = constant.WalletResultInvalid
		resp.Msg = "支付密码必须为6位数字"
		return resp, nil
	}
	current, err := s.d.Security.Get(ctx, uint64(req.Uid))
	if errors.Is(err, gorm.ErrRecordNotFound) {
		resp.Code = constant.WalletResultNotInitialized
		resp.Msg = "支付安全记录未初始化"
		return resp, nil
	}
	if err != nil {
		return nil, storageFailure("read payment security", err)
	}
	if current.PayPasswordHash != "" {
		resp.Code = constant.WalletResultConflict
		resp.Msg = "已设置支付密码，请使用修改入口"
		return resp, nil
	}
	hash, err := s.d.Passwords.PrepareHash(ctx, uint64(req.Uid), current.PasswordVer, req.PayPassword)
	if err != nil {
		if code, msg, ok := paysecurity.Rejection(err); ok {
			resp.Code, resp.Msg = code, msg
			return resp, nil
		}
		return nil, storageFailure("prepare payment password", err)
	}
	tx, err := xmysql.BeginTx(ctx, s.d.DB)
	if err != nil {
		return nil, storageFailure("begin password setup", err)
	}
	defer xmysql.Rollback(tx)
	locked, err := s.d.Security.GetTx(ctx, tx, uint64(req.Uid))
	if err != nil {
		return nil, storageFailure("lock payment security", err)
	}
	if locked.PayPasswordHash != "" || locked.PasswordVer != current.PasswordVer {
		resp.Code = constant.WalletResultConflict
		resp.Msg = "支付凭证已变化"
		return resp, nil
	}
	now, err := xmysql.NowMillis(ctx, tx)
	if err != nil {
		return nil, storageFailure("read password setup time", err)
	}
	if err := s.d.Security.SetPasswordTx(ctx, tx, uint64(req.Uid), locked.PasswordVer, hash, now); err != nil {
		return nil, storageFailure("set payment password", err)
	}
	if err := xmysql.Commit(tx); err != nil {
		return nil, storageFailure("commit password setup", err)
	}
	return resp, nil
}
