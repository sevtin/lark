package service

import (
	"context"
	"errors"

	"gorm.io/gorm"

	"lark/pkg/constant"
	dto "lark/pkg/proto/dto_wallet"
	pb "lark/pkg/proto/pb_wallet"
)

func (s *walletService) Detail(ctx context.Context, req *pb.DetailReq) (*pb.DetailResp, error) {
	resp := new(pb.DetailResp)
	if req.GetUid() <= 0 {
		resp.Code = constant.WalletResultInvalid
		resp.Msg = "可信用户身份不能为空"
		return resp, nil
	}
	wallet, err := s.d.Wallets.ByOwner(ctx, uint64(req.Uid), constant.WalletCurrency)
	if errors.Is(err, gorm.ErrRecordNotFound) {
		resp.Code = constant.WalletResultNotInitialized
		resp.Msg = "钱包未初始化"
		return resp, nil
	}
	if err != nil {
		return nil, storageFailure("query wallet", err)
	}
	security, err := s.d.Security.Get(ctx, uint64(req.Uid))
	if errors.Is(err, gorm.ErrRecordNotFound) {
		resp.Code = constant.WalletResultNotInitialized
		resp.Msg = "支付安全记录未初始化"
		return resp, nil
	}
	if err != nil {
		return nil, storageFailure("query payment security", err)
	}
	has := security.PayPasswordHash != ""
	resp.Data = &pb.WalletDetailData{
		Wallet: &dto.WalletView{
			WalletId:     wallet.WalletId,
			AssetType:    wallet.AssetType,
			Currency:     wallet.Currency,
			Balance:      wallet.Balance,
			FrozenAmount: wallet.FrozenAmount,
			Status:       wallet.Status,
			Ver:          wallet.Ver,
		},
		HasPayPassword:          has,
		CanRecharge:             s.d.Config.Simulated && (has || s.d.Config.Recharge.AllowWithoutPayPassword) && wallet.Status != constant.WalletDisabled,
		RequirePayPasswordSetup: !has,
	}
	return resp, nil
}
