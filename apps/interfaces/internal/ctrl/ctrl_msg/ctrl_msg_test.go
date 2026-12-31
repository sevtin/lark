package ctrl_msg

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/bytedance/sonic"
	"github.com/gin-gonic/gin"
	"google.golang.org/grpc"

	msg_client "lark/apps/msg/client"
	"lark/pkg/constant"
	pb "lark/pkg/proto/pb_msg"
	"lark/pkg/xhttp"
)

type spyClient struct {
	msg_client.MsgClient
	request *pb.SendReq
}

func (s *spyClient) Send(_ context.Context, r *pb.SendReq, _ ...grpc.CallOption) (*pb.SendResp, error) {
	s.request = r
	return &pb.SendResp{Data: &pb.AcceptedData{Accepted: true}}, nil
}
func TestSendUsesTrustedIdentityAndRejectsInvalidInput(t *testing.T) {
	gin.SetMode(gin.TestMode)
	client := new(spyClient)
	ctrl := NewMsgCtrl(client)
	router := gin.New()
	router.POST("/send", func(c *gin.Context) {
		c.Set(constant.USER_UID, int64(42))
		c.Set(constant.USER_JWT_SESSION_ID, int64(7))
		ctrl.Send(c)
	})
	for _, body := range []string{
		`{"expected_server_epoch":"test","uid":"999","session_id":"999","conv_type":2,"conv_id":"9","cli_msg_id":"550e8400-e29b-41d4-a716-446655440000","msg_type":1,"body":"{\"content\":\"hi\"}"}`,
		`{"conv_type":2,"conv_id":"9","cli_msg_id":"bad","msg_type":1,"body":"{}"}`,
	} {
		client.request = nil
		request := httptest.NewRequest(http.MethodPost, "/send", strings.NewReader(body))
		request.Header.Set("Content-Type", "application/json")
		router.ServeHTTP(httptest.NewRecorder(), request)
		if strings.Contains(body, "999") {
			if client.request == nil || client.request.Uid != 42 || client.request.SessionId != 7 {
				t.Fatal("untrusted HTTP identity reached RPC")
			}
		} else if client.request != nil {
			t.Fatal("invalid UUID reached RPC")
		}
	}
}

func TestWriteEndpointsRejectInvalidBindingBeforeRPC(t *testing.T) {
	gin.SetMode(gin.TestMode)
	// A nil client makes any accidental RPC invocation fail the test immediately.
	ctrl := NewMsgCtrl(nil)
	handlers := map[string]gin.HandlerFunc{
		"send": ctrl.Send, "mark_read": ctrl.MarkRead, "recall": ctrl.Recall,
		"update": ctrl.Update, "delete": ctrl.Delete, "pin": ctrl.Pin,
		"unpin": ctrl.Unpin, "forward": ctrl.Forward,
	}
	for name, handler := range handlers {
		t.Run(name, func(t *testing.T) {
			router := gin.New()
			router.POST("/write", handler)
			for _, body := range []string{
				`{}`,
				`{"conv_type":2,"conv_id":"9","msg_seq":"1","read_seq":"1","request_uuid":"bad","cli_msg_id":"bad","msg_type":1,"body":"{}","items":[]}`,
			} {
				request := httptest.NewRequest(http.MethodPost, "/write", strings.NewReader(body))
				request.Header.Set("Content-Type", "application/json")
				response := httptest.NewRecorder()
				router.ServeHTTP(response, request)
				var result struct {
					Code int32 `json:"code"`
				}
				err := sonic.Unmarshal(response.Body.Bytes(), &result)
				if err != nil || response.Code != http.StatusOK || result.Code != xhttp.ERROR_CODE_HTTP_REQ_PARAM_ERR {
					t.Fatalf("invalid request did not produce a binding error: %d %s", response.Code, response.Body.String())
				}
			}
		})
	}
}

type batchForwardSpy struct {
	msg_client.MsgClient
	request *pb.BatchForwardReq
}

func (s *batchForwardSpy) BatchForward(_ context.Context, req *pb.BatchForwardReq, _ ...grpc.CallOption) (*pb.BatchForwardResp, error) {
	s.request = req
	return &pb.BatchForwardResp{Data: &pb.BatchForwardData{Accepted: true}}, nil
}
func TestBatchForwardRequiresExplicitModeAndTrustedIdentity(t *testing.T) {
	gin.SetMode(gin.TestMode)
	for _, mode := range []string{"0", "1", "2", "3"} {
		client := new(batchForwardSpy)
		ctrl := NewMsgCtrl(client)
		router := gin.New()
		router.POST("/batch_forward", func(c *gin.Context) {
			c.Set(constant.USER_UID, int64(42))
			c.Set(constant.USER_JWT_SESSION_ID, int64(7))
			ctrl.BatchForward(c)
		})
		body := `{"uid":"999","session_id":"999","request_uuid":"550e8400-e29b-41d4-a716-446655440000","expected_server_epoch":"epoch","targets_gzip":"gzip","items":[{"conv_id":"9","conv_type":2,"msg_seq":"1","srv_msg_id":"1"}],"mode":` + mode + `}`
		request := httptest.NewRequest(http.MethodPost, "/batch_forward", strings.NewReader(body))
		request.Header.Set("Content-Type", "application/json")
		response := httptest.NewRecorder()
		router.ServeHTTP(response, request)
		if mode == "1" || mode == "2" {
			if client.request == nil || client.request.Uid != 42 || client.request.SessionId != 7 {
				t.Fatalf("mode %s: %s", mode, response.Body.String())
			}
		} else if client.request != nil {
			t.Fatalf("invalid mode %s reached RPC", mode)
		}
	}
}
