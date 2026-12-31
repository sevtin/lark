package ctrl_oss

import (
	"bytes"
	"context"
	"mime/multipart"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/bytedance/sonic"
	"github.com/gin-gonic/gin"
	"google.golang.org/grpc"

	oss_client "lark/apps/oss/client"
	"lark/pkg/constant"
	"lark/pkg/proto/pb_oss"
)

type captureClient struct {
	oss_client.OSSClient
	req *pb_oss.UploadReq
}

func (c *captureClient) UploadFile(ctx context.Context, req *pb_oss.UploadReq, opts ...grpc.CallOption) (*pb_oss.UploadResp, error) {
	c.req = req
	return &pb_oss.UploadResp{Data: &pb_oss.UploadData{ResourceId: "resource", Url: "https://files.test/files/resource"}}, nil
}
func TestMultipartForwardingAndValidation(t *testing.T) {
	for _, test := range []struct {
		name    string
		field   string
		content string
		count   int
		success bool
	}{
		{"valid", "file", "hello", 1, true}, {"empty", "file", "", 1, false}, {"wrong field", "photo", "hello", 1, false}, {"multiple", "file", "hello", 2, false},
	} {
		t.Run(test.name, func(t *testing.T) {
			var body bytes.Buffer
			writer := multipart.NewWriter(&body)
			for i := 0; i < test.count; i++ {
				part, err := writer.CreateFormFile(test.field, "test.txt")
				if err != nil {
					t.Fatal(err)
				}
				if _, err := part.Write([]byte(test.content)); err != nil {
					t.Fatal(err)
				}
			}
			_ = writer.WriteField("uid", "999")
			_ = writer.Close()
			client := &captureClient{}
			ctrl := NewOSSCtrl(client)
			engine := gin.New()
			engine.POST("/", func(ctx *gin.Context) { ctx.Set(constant.USER_UID, int64(7)) }, ctrl.UploadFile)
			req := httptest.NewRequest("POST", "/", &body)
			req.Header.Set("Content-Type", writer.FormDataContentType())
			response := httptest.NewRecorder()
			engine.ServeHTTP(response, req)
			var result struct {
				Code int32 `json:"code"`
			}
			if err := sonic.Unmarshal(response.Body.Bytes(), &result); err != nil {
				t.Fatal(err)
			}
			if test.success {
				if result.Code != 0 || client.req == nil || client.req.Uid != 7 || string(client.req.Content) != "hello" {
					t.Fatalf("forward failed: %v %s", client.req, response.Body.String())
				}
			} else if result.Code == 0 || client.req != nil {
				t.Fatalf("invalid upload forwarded: %s", response.Body.String())
			}
		})
	}
	ctx, _ := gin.CreateTestContext(httptest.NewRecorder())
	ctx.Request = httptest.NewRequest("POST", "/", strings.NewReader(strings.Repeat("x", (1<<20)+2)))
	ctx.Request.Header.Set("Content-Type", "multipart/form-data; boundary=invalid")
	if req := readUpload(ctx, 1); req != nil {
		t.Fatal("oversized request accepted")
	}
}
