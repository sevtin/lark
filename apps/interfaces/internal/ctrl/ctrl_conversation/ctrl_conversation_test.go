package ctrl_conversation

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"google.golang.org/grpc"
	conversation_client "lark/apps/conversation/client"
	"lark/pkg/constant"
	pb "lark/pkg/proto/pb_conversation"
)

type spyClient struct {
	conversation_client.ConversationClient
	request *pb.DetailsReq
}

type listSpyClient struct {
	conversation_client.ConversationClient
	request *pb.ListReq
}

func (s *listSpyClient) List(_ context.Context, r *pb.ListReq, _ ...grpc.CallOption) (*pb.ListResp, error) {
	s.request = r
	return &pb.ListResp{Data: &pb.ListData{NextCursor: "0:0"}}, nil
}

func (s *spyClient) Details(_ context.Context, r *pb.DetailsReq, _ ...grpc.CallOption) (*pb.DetailsResp, error) {
	s.request = r
	return &pb.DetailsResp{Data: &pb.DetailsData{}}, nil
}

type syncSpyClient struct {
	conversation_client.ConversationClient
	request *pb.SyncReq
}

func (s *syncSpyClient) Sync(_ context.Context, req *pb.SyncReq, _ ...grpc.CallOption) (*pb.SyncResp, error) {
	s.request = req
	return &pb.SyncResp{Data: &pb.SyncData{SyncToken: strings.Repeat("a", 48)}}, nil
}
func TestSyncBindingKeepsIdentityTrustedAndValidatesCursor(t *testing.T) {
	gin.SetMode(gin.TestMode)
	client := new(syncSpyClient)
	ctrl := NewConversationCtrl(client)
	router := gin.New()
	router.GET("/sync", func(c *gin.Context) { c.Set(constant.USER_UID, int64(42)); ctrl.Sync(c) })
	for _, query := range []string{"uid=999&limit=50&sync_token=" + strings.Repeat("a", 48), "limit=501", "sync_token=bad"} {
		client.request = nil
		response := httptest.NewRecorder()
		router.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/sync?"+query, nil))
		if strings.HasPrefix(query, "uid=") {
			if client.request == nil || client.request.Uid != 42 || client.request.Limit != 50 {
				t.Fatalf("untrusted identity: %v", client.request)
			}
			if !strings.Contains(response.Body.String(), `"sync_token"`) {
				t.Fatal(response.Body.String())
			}
		} else if client.request != nil {
			t.Fatalf("invalid query reached RPC: %s", query)
		}
	}
}

func TestDetailsJSONBindsExactIDsAndTrustedIdentity(t *testing.T) {
	gin.SetMode(gin.TestMode)
	client := new(spyClient)
	ctrl := NewConversationCtrl(client)
	router := gin.New()
	router.POST("/details", func(c *gin.Context) { c.Set(constant.USER_UID, int64(42)); ctrl.Details(c) })
	for _, body := range []string{`{"conv_ids":[9007199254740993]}`, `{"uid":999,"conv_ids":[1]}`, `{"conv_ids":[0]}`, `{}`, `{"conv_ids":[1],"limit":50}`} {
		client.request = nil
		request := httptest.NewRequest(http.MethodPost, "/details", strings.NewReader(body))
		request.Header.Set("Content-Type", "application/json")
		response := httptest.NewRecorder()
		router.ServeHTTP(response, request)
		if strings.Contains(body, "9007199254740993") {
			if client.request == nil || client.request.Uid != 42 || len(client.request.ConvIds) != 1 || client.request.ConvIds[0] != 9007199254740993 {
				t.Fatalf("batch identity/precision: %v, response: %s", client.request, response.Body.String())
			}
		} else if client.request != nil {
			t.Fatal("invalid ID reached RPC")
		}
	}
}

func TestListRejectsDetailsFields(t *testing.T) {
	gin.SetMode(gin.TestMode)
	client := new(listSpyClient)
	ctrl := NewConversationCtrl(client)
	router := gin.New()
	router.POST("/list", func(c *gin.Context) { c.Set(constant.USER_UID, int64(42)); ctrl.List(c) })
	for _, body := range []string{`{"limit":50}`, `{"uid":999,"limit":50}`, `{"conv_ids":[1]}`} {
		client.request = nil
		request := httptest.NewRequest(http.MethodPost, "/list", strings.NewReader(body))
		request.Header.Set("Content-Type", "application/json")
		response := httptest.NewRecorder()
		router.ServeHTTP(response, request)
		if strings.Contains(body, "conv_ids") || strings.Contains(body, "uid") {
			if client.request != nil || response.Code == http.StatusOK && strings.Contains(response.Body.String(), `"next_cursor"`) {
				t.Fatalf("details fields accepted by list: %s", response.Body.String())
			}
		} else if client.request == nil || client.request.Uid != 42 || client.request.Limit != 50 {
			t.Fatalf("list identity or limit: %v, response: %s", client.request, response.Body.String())
		}
	}
}
