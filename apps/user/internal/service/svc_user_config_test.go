package service

import (
	"context"
	"errors"
	"testing"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"lark/domain/repo"
	"lark/pkg/constant"
	"lark/pkg/proto/dto_user"
	pb "lark/pkg/proto/pb_user"
)

type configQueryRepository struct {
	repo.UserConfigRepository
	uid     int64
	result  *dto_user.UserConfig
	failure error
}

func (r *configQueryRepository) Get(_ context.Context, uid int64) (*dto_user.UserConfig, error) {
	r.uid = uid
	return r.result, r.failure
}

func TestConfigResponseReusesQueryDTOAndExplicitUID(t *testing.T) {
	data := &dto_user.UserConfig{FriendPolicy: 0, NotifyEnabled: false}
	repository := &configQueryRepository{result: data}
	service := &userService{configRepo: repository}
	response, err := service.Config(t.Context(), &pb.ConfigReq{Uid: 42})
	if err != nil || response.GetCode() != 0 || response.Data != data || repository.uid != 42 {
		t.Fatalf("query DTO or explicit request UID was lost: %v, %v", response, err)
	}
}

func TestConfigBusinessAndInfrastructureFailuresUseDifferentChannels(t *testing.T) {
	service := &userService{configRepo: &configQueryRepository{failure: repo.ErrNotFound}}
	response, err := service.Config(t.Context(), &pb.ConfigReq{Uid: 42})
	if err != nil || response.GetCode() != constant.USER_RESULT_NOT_FOUND || response.Data != nil {
		t.Fatalf("business failure must use Resp.Code/Msg: %v, %v", response, err)
	}
	service.configRepo = &configQueryRepository{failure: errors.New("database unavailable")}
	response, err = service.Config(t.Context(), &pb.ConfigReq{Uid: 42})
	if response != nil || status.Code(err) != codes.Internal {
		t.Fatalf("infrastructure failure must remain an RPC error: %v, %v", response, err)
	}
}
