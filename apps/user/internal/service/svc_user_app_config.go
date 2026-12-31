package service

import (
	"context"
	"strings"

	pb "lark/pkg/proto/pb_user"
)

// AppConfig 仅下发客户端公开地址，不暴露服务发现、凭证等内部配置。
func (s *userService) AppConfig(context.Context, *pb.AppConfigReq) (*pb.AppConfigResp, error) {
	return &pb.AppConfigResp{
		Msg: "成功",
		Data: &pb.AppConfigData{
			ResourceUrl: strings.TrimRight(s.cfg.AppConfig.ResourceURL, "/"),
			ApiUrl:      strings.TrimRight(s.cfg.AppConfig.APIURL, "/"),
		},
	}, nil
}
