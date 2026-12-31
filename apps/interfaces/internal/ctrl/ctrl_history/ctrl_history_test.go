package ctrl_history

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"google.golang.org/grpc"
	history_client "lark/apps/history/client"
	"lark/pkg/constant"
	pb "lark/pkg/proto/pb_history"
)

type spyClient struct {
	history_client.HistoryClient
	request *pb.ListReq
}

func (s *spyClient) List(_ context.Context, r *pb.ListReq, _ ...grpc.CallOption) (*pb.ListResp, error) {
	s.request = r
	return &pb.ListResp{Data: &pb.ListData{NextSeq: 9007199254740993}}, nil
}
func TestQueryBindingAndTrustedIdentity(t *testing.T) {
	gin.SetMode(gin.TestMode)
	client := new(spyClient)
	ctrl := NewHistoryCtrl(client)
	router := gin.New()
	router.GET("/list", func(c *gin.Context) { c.Set(constant.USER_UID, int64(42)); ctrl.List(c) })
	for _, test := range []struct {
		query string
		valid bool
	}{
		{"conv_type=2&conv_id=9007199254740993&seq=9007199254740992&direction=forward&limit=10&uid=999", true},
		{"conv_type=2&conv_id=9007199254740993&seq=9007199254740992&direction=forward&limit=10&uid=999&include_peer_read=true", true},
		{"conv_type=2&conv_id=9&include_peer_read=invalid", false},
		{"conv_id=9", false}, {"conv_type=4&conv_id=9", false}, {"conv_type=2&conv_id=9&direction=invalid", false}, {"conv_type=2&conv_id=9&limit=101", false},
	} {
		client.request = nil
		w := httptest.NewRecorder()
		router.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/list?"+test.query, nil))
		if test.valid {
			if client.request == nil || client.request.Uid != 42 || client.request.ConvId != 9007199254740993 || client.request.Seq != 9007199254740992 || client.request.Direction != "forward" {
				t.Fatalf("incorrect request: %v", client.request)
			}
			if client.request.IncludePeerRead != strings.Contains(test.query, "include_peer_read=true") {
				t.Fatalf("peer snapshot option lost: %v", client.request)
			}
			if !strings.Contains(w.Body.String(), `"next_seq":"9007199254740993"`) {
				t.Fatalf("cursor precision lost: %s", w.Body.String())
			}
		} else if client.request != nil {
			t.Fatalf("invalid query reached RPC: %s", test.query)
		}
	}
}
