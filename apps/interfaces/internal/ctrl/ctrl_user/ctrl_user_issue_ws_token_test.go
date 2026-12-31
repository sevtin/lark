package ctrl_user

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"google.golang.org/grpc"

	user_client "lark/apps/user/client"
	"lark/pkg/constant"
	pb "lark/pkg/proto/pb_user"
)

type wsTokenSpy struct {
	user_client.UserClient
	request *pb.IssueWsTokenReq
}

func (s *wsTokenSpy) IssueWsToken(ctx context.Context, req *pb.IssueWsTokenReq, opts ...grpc.CallOption) (*pb.IssueWsTokenResp, error) {
	s.request = req
	return &pb.IssueWsTokenResp{Data: &pb.WsToken{Token: "test"}}, nil
}
func TestIssueWsTokenUsesTrustedIdentity(t *testing.T) {
	spy := new(wsTokenSpy)
	ctrl := NewUserCtrl(spy)
	router := gin.New()
	router.POST("/issue", func(c *gin.Context) {
		c.Set(constant.USER_UID, int64(42))
		c.Set(constant.USER_PLATFORM, int32(5))
		ctrl.IssueWsToken(c)
	})
	req := httptest.NewRequest(http.MethodPost, "/issue", strings.NewReader(`{"uid":"999","platform":1}`))
	req.Header.Set("Content-Type", "application/json")
	router.ServeHTTP(httptest.NewRecorder(), req)
	if spy.request == nil || spy.request.Uid != 42 || spy.request.Platform != 5 {
		t.Fatal("HTTP input replaced trusted identity")
	}
}
