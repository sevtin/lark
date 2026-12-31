package service

import (
	"context"
	"errors"
	"time"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"lark/domain/cache"
	"lark/pkg/constant"
	pb "lark/pkg/proto/pb_user"
)

const (
	// codeIPRequestsPerHour 限制同一 IP 每小时可请求发送验证码的次数。
	codeIPRequestsPerHour = 30
	// codePhoneRequestsPerHour 限制同一手机号每小时可请求发送验证码的次数。
	codePhoneRequestsPerHour = 10
	// codeDeliveryCleanupTimeout 是验证码发送失败后清理预留记录的超时。
	codeDeliveryCleanupTimeout = 2 * time.Second
)

func (s *userService) SendCode(ctx context.Context, req *pb.SendCodeReq) (*pb.SendCodeResp, error) {
	if req.Purpose != "sign_up" && req.Purpose != "reset_password" {
		return &pb.SendCodeResp{Code: constant.USER_RESULT_INVALID_ARGUMENT, Msg: "验证码用途不正确"}, nil
	}
	if err := s.codeCache.Allow(ctx, "code:ip:"+req.ClientIp, codeIPRequestsPerHour, time.Hour); err != nil {
		if errors.Is(err, cache.ErrRateLimit) {
			return &pb.SendCodeResp{Code: constant.USER_RESULT_TOO_MANY_REQUESTS, Msg: "当前IP请求验证码过于频繁，请稍后再试"}, nil
		}
		return nil, status.Errorf(codes.Internal, "check verification IP limit: %v", err)
	}
	if err := s.codeCache.Allow(ctx, "code:phone:"+req.CountryCode+":"+req.Phone, codePhoneRequestsPerHour, time.Hour); err != nil {
		if errors.Is(err, cache.ErrRateLimit) {
			return &pb.SendCodeResp{Code: constant.USER_RESULT_TOO_MANY_REQUESTS, Msg: "该手机号请求验证码次数过多，请稍后再试"}, nil
		}
		return nil, status.Errorf(codes.Internal, "check phone verification quota: %v", err)
	}
	code, err := s.newVerificationCode()
	if err != nil {
		return nil, status.Errorf(codes.Internal, "generate verification code: %v", err)
	}
	if s.cfg.Code.Mode == "development" {
		code = s.cfg.Code.DevelopmentCode
	}
	if err := s.codeCache.Reserve(ctx, req.CountryCode, req.Phone, req.Purpose, code); err != nil {
		if errors.Is(err, cache.ErrRateLimit) {
			return &pb.SendCodeResp{Code: constant.USER_RESULT_TOO_MANY_REQUESTS, Msg: "验证码刚刚已发送，请稍后再试"}, nil
		}
		return nil, status.Errorf(codes.Internal, "reserve verification code: %v", err)
	}
	if err := s.sender.Send(ctx, req.CountryCode, req.Phone, req.Purpose, code); err != nil {
		cleanupCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), codeDeliveryCleanupTimeout)
		defer cancel()
		if cleanupErr := s.codeCache.Cancel(cleanupCtx, req.CountryCode, req.Phone, req.Purpose, code); cleanupErr != nil {
			return nil, status.Errorf(codes.Internal, "verification delivery failed: %v; revoke code failed: %v", err, cleanupErr)
		}
		return nil, status.Errorf(codes.Internal, "send verification code: %v", err)
	}
	return &pb.SendCodeResp{Msg: "成功", Data: &pb.SendCodeData{RetryAfter: int32(cache.UserCodeResendInterval / time.Second)}}, nil
}
