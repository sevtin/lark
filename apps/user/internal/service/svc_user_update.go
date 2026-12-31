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

func (s *userService) Update(ctx context.Context, req *pb.UpdateReq) (*pb.UpdateResp, error) {
	now := s.nowMillis()
	values := make(map[string]any)
	if req.Nickname != nil {
		values["nickname"] = *req.Nickname
	}
	if req.Bio != nil {
		values["bio"] = *req.Bio
	}
	if req.FirstName != nil {
		values["first_name"] = *req.FirstName
	}
	if req.LastName != nil {
		values["last_name"] = *req.LastName
	}
	if req.Gender != nil {
		values["gender"] = *req.Gender
	}
	if req.BirthDate != nil {
		if *req.BirthDate == "" {
			values["birth_date"] = nil
		} else {
			values["birth_date"] = *req.BirthDate
		}
	}
	if req.CityId != nil {
		values["city_id"] = *req.CityId
	}
	if req.Timezone != nil {
		values["timezone"] = *req.Timezone
	}
	if req.AvatarSmall != nil {
		values["avatar_small"] = *req.AvatarSmall
	}
	if req.AvatarMedium != nil {
		values["avatar_medium"] = *req.AvatarMedium
	}
	if req.AvatarLarge != nil {
		values["avatar_large"] = *req.AvatarLarge
	}

	if len(values) != 0 {
		values["updated_ts"] = now
	}
	if req.Nickname != nil || req.AvatarSmall != nil || req.AvatarMedium != nil || req.AvatarLarge != nil {
		ticket, err := s.invalidateSender(ctx, req.Uid)
		if err != nil {
			return nil, err
		}
		defer s.scheduleSenderDelete(ticket)
	}
	if req.AccountId == nil {
		if len(values) != 0 {
			if err := s.profileRepo.Update(ctx, req.Uid, values); err != nil {
				return nil, status.Errorf(codes.Internal, "update user profile fields: %v", err)
			}
		}
		return &pb.UpdateResp{Msg: "成功", Data: &pb.Empty{}}, nil
	}
	if len(values) == 0 {
		if err := s.accountRepo.SetAccountID(ctx, req.Uid, *req.AccountId, now); err != nil {
			if errors.Is(err, repo.ErrConflict) {
				return &pb.UpdateResp{Code: constant.USER_RESULT_CONFLICT, Msg: "账号ID已被占用"}, nil
			}
			return nil, status.Errorf(codes.Internal, "update public account ID: %v", err)
		}
		return &pb.UpdateResp{Msg: "成功", Data: &pb.Empty{}}, nil
	}

	tx, err := xmysql.BeginTx(ctx, s.db)
	if err != nil {
		return nil, status.Errorf(codes.Internal, "begin account and profile update: %v", err)
	}
	defer xmysql.Rollback(tx)
	if err := s.accountRepo.LockTx(ctx, tx, req.Uid); err != nil {
		if errors.Is(err, repo.ErrNotFound) {
			return &pb.UpdateResp{Code: constant.USER_RESULT_NOT_FOUND, Msg: "要修改的账号不存在"}, nil
		}
		return nil, status.Errorf(codes.Internal, "lock account for combined update: %v", err)
	}
	if err := s.accountRepo.SetAccountIDTx(ctx, tx, req.Uid, *req.AccountId, now); err != nil {
		if errors.Is(err, repo.ErrConflict) {
			return &pb.UpdateResp{Code: constant.USER_RESULT_CONFLICT, Msg: "账号ID已被占用"}, nil
		}
		return nil, status.Errorf(codes.Internal, "update account ID in combined update: %v", err)
	}
	if err := s.profileRepo.UpdateTx(ctx, tx, req.Uid, values); err != nil {
		return nil, status.Errorf(codes.Internal, "update profile in combined update: %v", err)
	}
	if err := xmysql.Commit(tx); err != nil {
		return nil, status.Errorf(codes.Internal, "commit account and profile update: %v", err)
	}
	return &pb.UpdateResp{Msg: "成功", Data: &pb.Empty{}}, nil
}
