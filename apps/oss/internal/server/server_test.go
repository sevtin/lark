package server

import (
	"bytes"
	"context"
	"image"
	"image/png"
	"net"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/status"
	"google.golang.org/grpc/test/bufconn"

	"lark/apps/oss/internal/config"
	"lark/apps/oss/internal/service"
	"lark/apps/oss/internal/storage"
	"lark/pkg/common/xrpc"
	"lark/pkg/proto/pb_oss"
)

func TestUploadRPCAndPublicResources(t *testing.T) {
	cfg := &config.Config{StorageDir: t.TempDir(), PublicBaseURL: "https://files.example.test", ServiceSecret: strings.Repeat("s", 32)}
	local, err := storage.NewLocal(cfg)
	if err != nil {
		t.Fatal(err)
	}
	business := service.NewOSSService(local)
	rpcServer := NewServer(cfg, business)
	listener := bufconn.Listen(1 << 20)
	defer listener.Close()
	go func() { _ = rpcServer.Serve(listener) }()
	defer rpcServer.Stop()
	dialer := grpc.WithContextDialer(func(context.Context, string) (net.Conn, error) { return listener.Dial() })
	conn, err := grpc.NewClient("passthrough:///oss", dialer, grpc.WithTransportCredentials(insecure.NewCredentials()), grpc.WithUnaryInterceptor(xrpc.ClientAuth(cfg.ServiceSecret, 10*time.Second)))
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	client := pb_oss.NewOSSServiceClient(conn)
	anonymous, err := grpc.NewClient("passthrough:///oss", dialer, grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		t.Fatal(err)
	}
	defer anonymous.Close()
	if _, err := pb_oss.NewOSSServiceClient(anonymous).UploadFile(context.Background(), &pb_oss.UploadReq{Content: []byte("x")}); status.Code(err) != codes.Unauthenticated {
		t.Fatalf("missing internal auth: %v", err)
	}

	// 大于默认gRPC接收上限的文件应完整往返，原始路径不可成为存储路径。
	content := bytes.Repeat([]byte("a"), 2<<20)
	result, err := client.UploadFile(context.Background(), &pb_oss.UploadReq{Uid: 7, FileName: "../../test.txt", Content: content})
	if err != nil || result.GetCode() != 0 || result.GetData() == nil {
		t.Fatalf("upload: %v %v", result, err)
	}
	data := result.Data
	if data.FileName != "test.txt" || data.SizeBytes != int64(len(content)) || strings.Contains(data.ResourceId, "/") || data.Url != cfg.PublicBaseURL+"/files/"+data.ResourceId {
		t.Fatalf("unexpected metadata: %v", data)
	}
	resolved, err := client.Resolve(context.Background(), &pb_oss.ResolveReq{Uid: 7, ResourceId: data.ResourceId})
	if err != nil || resolved.GetData().GetUrl() != data.Url {
		t.Fatalf("resolve: %v %v", resolved, err)
	}
	public := NewHTTPServer(local)
	get := func(method, path string) *httptest.ResponseRecorder {
		response := httptest.NewRecorder()
		public.Engine.ServeHTTP(response, httptest.NewRequest(method, path, nil))
		return response
	}
	response := get("GET", "/files/"+data.ResourceId)
	if response.Code != 200 || !bytes.Equal(response.Body.Bytes(), content) || !strings.HasPrefix(response.Header().Get("Content-Disposition"), "attachment") {
		t.Fatalf("public GET: %d %v", response.Code, response.Header())
	}
	if response := get("HEAD", "/files/"+data.ResourceId); response.Code != 200 || response.Body.Len() != 0 {
		t.Fatalf("HEAD: %d", response.Code)
	}
	rangeReq := httptest.NewRequest("GET", "/files/"+data.ResourceId, nil)
	rangeReq.Header.Set("Range", "bytes=0-9")
	rangeResp := httptest.NewRecorder()
	public.Engine.ServeHTTP(rangeResp, rangeReq)
	if rangeResp.Code != 206 || rangeResp.Body.Len() != 10 {
		t.Fatalf("range: %d", rangeResp.Code)
	}
	for _, path := range []string{"/files/not-a-resource", "/files/.upload-secret", "/files/00000000-0000-4000-8000-000000000000.txt", "/files/"} {
		if r := get("GET", path); r.Code != 404 {
			t.Fatalf("exposed %s: %d", path, r.Code)
		}
	}
	var encoded bytes.Buffer
	if err := png.Encode(&encoded, image.NewRGBA(image.Rect(0, 0, 3, 4))); err != nil {
		t.Fatal(err)
	}
	for _, upload := range []func(context.Context, *pb_oss.UploadReq, ...grpc.CallOption) (*pb_oss.UploadResp, error){client.UploadImage, client.UploadAvatar} {
		result, err := upload(context.Background(), &pb_oss.UploadReq{Uid: 7, FileName: "fake.html", Content: encoded.Bytes()})
		if err != nil || result.GetCode() != 0 || result.GetData().GetWidth() != 3 || result.GetData().GetHeight() != 4 || !strings.HasSuffix(result.GetData().GetResourceId(), ".png") {
			t.Fatalf("image upload: %v %v", result, err)
		}
		r := get("GET", "/files/"+result.Data.ResourceId)
		if r.Code != 200 || r.Header().Get("Content-Type") != "image/png" || r.Header().Get("Content-Disposition") != "" {
			t.Fatalf("image GET: %v", r)
		}
	}
	for _, content := range [][]byte{nil, []byte("not an image")} {
		result, err := client.UploadImage(context.Background(), &pb_oss.UploadReq{Uid: 7, FileName: "fake.png", Content: content})
		if err != nil || result.GetCode() == 0 {
			t.Fatalf("accepted invalid image: %v %v", result, err)
		}
	}
	tooLarge, err := client.UploadAvatar(context.Background(), &pb_oss.UploadReq{Uid: 7, FileName: "large.png", Content: make([]byte, pb_oss.MaxAvatarBytes+1)})
	if err != nil || tooLarge.GetCode() == 0 {
		t.Fatalf("avatar limit: %v %v", tooLarge, err)
	}
	entries, err := os.ReadDir(cfg.StorageDir)
	if err != nil || len(entries) != 3 {
		t.Fatalf("unexpected files: %v %v", entries, err)
	}
	for _, entry := range entries {
		if strings.HasPrefix(entry.Name(), ".upload-") {
			t.Fatal("temporary file leaked")
		}
	}
	// 取消的上传不能发布资源。
	canceled, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := local.Save(canceled, "cancel.txt", []byte("x")); err == nil {
		t.Fatal("canceled upload succeeded")
	}
	if matches, _ := filepath.Glob(filepath.Join(cfg.StorageDir, ".upload-*")); len(matches) != 0 {
		t.Fatal("canceled temporary file leaked")
	}
	missing, err := client.Resolve(context.Background(), &pb_oss.ResolveReq{ResourceId: "../../secret"})
	if err != nil || missing.Code != 404 {
		t.Fatalf("traversal resolve: %v %v", missing, err)
	}
}
