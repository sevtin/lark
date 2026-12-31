package service

import (
	"testing"

	"lark/apps/user/internal/config"
	pb "lark/pkg/proto/pb_user"
)

func TestAppConfigPublicURLs(t *testing.T) {
	s := &userService{cfg: &config.Config{AppConfig: config.AppConfig{ResourceURL: "https://cdn.example.com/files/", APIURL: "https://api.example.com/v1/"}}}
	resp, err := s.AppConfig(t.Context(), &pb.AppConfigReq{})
	if err != nil || resp.GetCode() != 0 || resp.GetData().GetResourceUrl() != "https://cdn.example.com/files" || resp.GetData().GetApiUrl() != "https://api.example.com/v1" {
		t.Fatalf("app config: %v %v", resp, err)
	}
}
