package ctrl_friend

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"google.golang.org/grpc"
	friend_client "lark/apps/friend/client"
	"lark/pkg/constant"
	pb "lark/pkg/proto/pb_friend"
)

type openConversationSpy struct {
	friend_client.FriendClient
	request *pb.OpenConversationReq
}

func (s *openConversationSpy) OpenConversation(ctx context.Context, req *pb.OpenConversationReq, opts ...grpc.CallOption) (*pb.OpenConversationResp, error) {
	s.request = req
	return &pb.OpenConversationResp{Data: &pb.OpenConversationData{ConvId: 9007199254740993}}, nil
}
func TestOpenConversationUsesTrustedIdentityAndValidatesTarget(t *testing.T) {
	spy := new(openConversationSpy)
	controller := NewFriendCtrl(spy)
	router := gin.New()
	router.POST("/open", func(c *gin.Context) { c.Set(constant.USER_UID, int64(42)); controller.OpenConversation(c) })
	for _, body := range []string{`{"uid":"99","target_uid":"9007199254740993"}`, `{}`} {
		spy.request = nil
		req := httptest.NewRequest(http.MethodPost, "/open", strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		router.ServeHTTP(httptest.NewRecorder(), req)
		if body == `{}` {
			if spy.request != nil {
				t.Fatal("missing target reached RPC")
			}
		} else if spy.request == nil || spy.request.Uid != 42 || spy.request.TargetUid != 9007199254740993 {
			t.Fatal("untrusted identity or lost target precision")
		}
	}
}
