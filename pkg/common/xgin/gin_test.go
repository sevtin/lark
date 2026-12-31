package xgin

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"math"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"lark/pkg/constant"
	"lark/pkg/xhttp"
)

func TestErrorsAbortHandlerChain(t *testing.T) {
	for _, tc := range []struct {
		name  string
		check gin.HandlerFunc
		code  int32
	}{
		{"json", func(ctx *gin.Context) {
			var params struct {
				Name string `json:"name" binding:"required"`
			}
			_ = BindJSON(ctx, &params)
		}, xhttp.ERROR_CODE_HTTP_REQ_PARAM_ERR},
		{"form", func(ctx *gin.Context) {
			var params struct {
				Name string `form:"name" binding:"required"`
			}
			_ = ShouldBind(ctx, &params)
		}, xhttp.ERROR_CODE_HTTP_REQ_PARAM_ERR},
		{"query", func(ctx *gin.Context) {
			var params struct {
				Name string `form:"name" binding:"required"`
			}
			_ = ShouldBindQuery(ctx, &params)
		}, xhttp.ERROR_CODE_HTTP_REQ_PARAM_ERR},
		{"uid", func(ctx *gin.Context) { GetUid(ctx) }, xhttp.ERROR_CODE_HTTP_USER_ID_DOESNOT_EXIST},
		{"platform", func(ctx *gin.Context) { GetPlatform(ctx) }, xhttp.ERROR_CODE_HTTP_PLATFORM_DOESNOT_EXIST},
	} {
		t.Run(tc.name, func(t *testing.T) {
			engine := gin.New()
			called := false
			engine.POST("/", tc.check, func(ctx *gin.Context) {
				called = true
				xhttp.Success(ctx)
			})
			response := httptest.NewRecorder()
			engine.ServeHTTP(response, httptest.NewRequest(http.MethodPost, "/", strings.NewReader(`{}`)))
			if called {
				t.Error("handler ran after error response")
			}
			var result xhttp.Result
			if err := json.Unmarshal(response.Body.Bytes(), &result); err != nil {
				t.Fatal(err)
			}
			if response.Code != http.StatusOK || result.Code != tc.code {
				t.Fatalf("unexpected response: %d %s", response.Code, response.Body.String())
			}
		})
	}
}

func TestParseIntegerFloatBoundaries(t *testing.T) {
	for _, tc := range []struct {
		name    string
		value   any
		bits    int
		want    int64
		wantErr bool
	}{
		{"large float64", float64(9223372036854774784), 64, 9223372036854774784, false},
		{"large float32", float32(1234567936), 32, 1234567936, false},
		{"max int32", float64(math.MaxInt32), 32, math.MaxInt32, false},
		{"min int64", float64(math.MinInt64), 64, math.MinInt64, false},
		{"float64 overflow", float64(math.MaxInt64), 64, 0, true},
		{"float32 overflow", float32(math.MaxInt32), 32, 0, true},
		{"fraction64", float64(1.5), 64, 0, true},
		{"fraction32", float32(1.5), 32, 0, true},
		{"nan", math.NaN(), 64, 0, true},
		{"infinity", math.Inf(1), 64, 0, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := parseInteger(tc.value, tc.bits)
			if (err != nil) != tc.wantErr || (!tc.wantErr && got != tc.want) {
				t.Fatalf("parseInteger(%v, %d) = %d, %v; want %d, error %v", tc.value, tc.bits, got, err, tc.want, tc.wantErr)
			}
		})
	}
}

func TestBindJSONOwnsErrorResponse(t *testing.T) {
	for _, body := range []string{`{`, `{}`, `{"name":"valid"}`} {
		t.Run(body, func(t *testing.T) {
			response := httptest.NewRecorder()
			ctx, _ := gin.CreateTestContext(response)
			ctx.Request = httptest.NewRequest("POST", "/", strings.NewReader(body))
			ctx.Request.Header.Set("Content-Type", "application/json")
			var params struct {
				Name string `json:"name" binding:"required"`
			}
			err := BindJSON(ctx, &params)
			if body == `{"name":"valid"}` {
				if err != nil || response.Body.Len() != 0 || ctx.IsAborted() {
					t.Fatalf("unexpected response: %s, %v", response.Body.String(), err)
				}
				return
			}
			if err == nil || response.Code != http.StatusOK {
				t.Fatalf("status = %d, error = %v", response.Code, err)
			}
			var result map[string]any
			if err := json.Unmarshal(response.Body.Bytes(), &result); err != nil {
				t.Fatal(err)
			}
			if result["code"] == float64(0) {
				t.Fatal("missing error code")
			}
			if result["msg"] != err.Error() {
				t.Fatalf("error message = %v, want %q", result["msg"], err.Error())
			}
		})
	}
}

func TestServeCancellationAndListenError(t *testing.T) {
	server := NewGinServer()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- server.Serve(ctx, listener) }()
	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("server did not stop")
	}
	occupied, err := net.Listen("tcp", ":0")
	if err != nil {
		t.Fatal(err)
	}
	defer occupied.Close()
	if err := server.RunContext(context.Background(), occupied.Addr().(*net.TCPAddr).Port); err == nil {
		t.Fatal("lost listen failure")
	}
	for _, port := range []int{-1, 65536} {
		if err := server.RunContext(context.Background(), port); err == nil {
			t.Errorf("accepted invalid port %d", port)
		}
	}
}

type cancelingListener struct {
	net.Listener
	cancel context.CancelFunc
	err    error
}

func (l *cancelingListener) Accept() (net.Conn, error) {
	l.cancel()
	return nil, l.err
}

func TestServePreservesFailureDuringCancellation(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	wantErr := errors.New("listener failed during cancellation")
	err = NewGinServer().Serve(ctx, &cancelingListener{Listener: listener, cancel: cancel, err: wantErr})
	if !errors.Is(err, wantErr) {
		t.Fatalf("Serve() = %v, want %v", err, wantErr)
	}
}

func TestIdentityValuesRemainDecimalAndRejectInvalidTypes(t *testing.T) {
	for _, tc := range []struct {
		name  string
		value any
		want  int64
	}{
		{"leading zero", "010", 10},
		{"decimal eight", "08", 8},
		{"boolean", true, 0},
		{"negative", int64(-1), 0},
		{"fraction", 1.5, 0},
		{"overflow", "9223372036854775808", 0},
		{"integer", int64(42), 42},
		{"json float", float64(10000000), 10000000},
	} {
		t.Run(tc.name, func(t *testing.T) {
			response := httptest.NewRecorder()
			ctx, _ := gin.CreateTestContext(response)
			ctx.Set(constant.USER_UID, tc.value)
			if got := GetUid(ctx); got != tc.want {
				t.Fatalf("GetUid(%v) = %d, want %d", tc.value, got, tc.want)
			}
			if ctx.IsAborted() != (tc.want == 0) {
				t.Fatalf("unexpected abort state for UID %v", tc.value)
			}
		})
	}
	for _, tc := range []struct {
		value any
		want  int32
	}{
		{"010", 10}, {true, 0}, {int64(-1), 0}, {"4294967297", 0}, {int64(4294967297), 0}, {float64(1), 1},
	} {
		ctx, _ := gin.CreateTestContext(httptest.NewRecorder())
		ctx.Set(constant.USER_PLATFORM, tc.value)
		if got := GetPlatform(ctx); got != tc.want {
			t.Errorf("GetPlatform(%v) = %d, want %d", tc.value, got, tc.want)
		}
		if ctx.IsAborted() != (tc.want == 0) {
			t.Errorf("unexpected abort state for platform %v", tc.value)
		}
	}
}

type failingListener struct {
	conn     net.Conn
	failure  chan struct{}
	once     sync.Once
	accepted bool
}

func (l *failingListener) Accept() (net.Conn, error) {
	if !l.accepted {
		l.accepted = true
		return l.conn, nil
	}
	<-l.failure
	return nil, errors.New("listener failed")
}
func (l *failingListener) Close() error { l.once.Do(func() { close(l.failure) }); return nil }
func (*failingListener) Addr() net.Addr { return &net.TCPAddr{} }

func TestServeFailureClosesActiveConnections(t *testing.T) {
	server := NewGinServer()
	started, canceled := make(chan struct{}), make(chan struct{})
	server.Engine.GET("/", func(ctx *gin.Context) {
		close(started)
		<-ctx.Request.Context().Done()
		close(canceled)
	})
	serverConn, clientConn := net.Pipe()
	defer serverConn.Close()
	defer clientConn.Close()
	listener := &failingListener{conn: serverConn, failure: make(chan struct{})}
	defer listener.Close()
	done := make(chan error, 1)
	go func() { done <- server.Serve(context.Background(), listener) }()
	if err := clientConn.SetWriteDeadline(time.Now().Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	if _, err := clientConn.Write([]byte("GET / HTTP/1.1\r\nHost: localhost\r\n\r\n")); err != nil {
		t.Fatal(err)
	}
	select {
	case <-started:
	case <-time.After(time.Second):
		t.Fatal("handler did not start")
	}
	_ = listener.Close()
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("lost listener error")
		}
	case <-time.After(time.Second):
		t.Fatal("Serve did not return")
	}
	select {
	case <-canceled:
	case <-time.After(200 * time.Millisecond):
		t.Fatal("Serve returned with an active connection")
	}
}

func TestServeShutdownWaitsForActiveRequest(t *testing.T) {
	server := NewGinServer()
	started, release := make(chan struct{}), make(chan struct{})
	finish := sync.OnceFunc(func() { close(release) })
	defer finish()
	server.Engine.GET("/", func(ctx *gin.Context) {
		close(started)
		<-release
		ctx.String(http.StatusOK, "completed")
	})
	serverConn, clientConn := net.Pipe()
	defer serverConn.Close()
	defer clientConn.Close()
	listener := &failingListener{conn: serverConn, failure: make(chan struct{})}
	defer listener.Close()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- server.Serve(ctx, listener) }()
	transport := &http.Transport{DialContext: func(context.Context, string, string) (net.Conn, error) {
		return clientConn, nil
	}}
	defer transport.CloseIdleConnections()
	client := &http.Client{Transport: transport, Timeout: 2 * time.Second}
	responseDone := make(chan error, 1)
	go func() {
		response, err := client.Get("http://localhost/")
		if err == nil {
			defer response.Body.Close()
			var body []byte
			body, err = io.ReadAll(response.Body)
			if err == nil && (response.StatusCode != http.StatusOK || string(body) != "completed") {
				err = errors.New("incomplete response during graceful shutdown")
			}
		}
		responseDone <- err
	}()
	select {
	case <-started:
	case <-time.After(2 * time.Second):
		t.Fatal("request did not start")
	}
	cancel()
	select {
	case <-listener.failure:
	case <-time.After(time.Second):
		t.Fatal("shutdown did not close the listener")
	}
	select {
	case err := <-done:
		t.Fatalf("Serve returned before the active request completed: %v", err)
	default:
	}
	finish()
	if err := <-responseDone; err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("Serve did not finish after the active request completed")
	}
}

func TestLegacyRunFailsOnListenError(t *testing.T) {
	listener, err := net.Listen("tcp", ":0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	defer func() {
		if recover() == nil {
			t.Error("Run silently returned after startup failure")
		}
	}()
	NewGinServer().Run(listener.Addr().(*net.TCPAddr).Port)
}
