package ws

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"lark/pkg/conf"

	"github.com/gin-gonic/gin"
	"github.com/gorilla/websocket"
)

func TestUpgradeFailureReturnsOneJSONResponse(t *testing.T) {
	h := NewHub(&conf.WsServer{MaxConnections: 1}, nil)
	recorder := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(recorder)
	ctx.Request = httptest.NewRequest(http.MethodGet, "/ws?uid=1&platform=1", nil)
	h.handleUpgrade(ctx)
	var response struct {
		Code int32 `json:"code"`
	}
	if err := json.Unmarshal(recorder.Body.Bytes(), &response); err != nil {
		t.Fatalf("upgrade failure returned malformed JSON: %q: %v", recorder.Body.String(), err)
	}
	if response.Code != ERROR_CODE_HTTP_UPGRADER_FAILED || recorder.Code != http.StatusBadRequest {
		t.Fatalf("unexpected upgrade response: status=%d body=%s", recorder.Code, recorder.Body.String())
	}
	if recorder.Header().Get("Content-Type") != "application/json; charset=utf-8" || recorder.Header().Get("Sec-Websocket-Version") != "13" {
		t.Fatalf("unexpected handshake error headers: %v", recorder.Header())
	}
	if h.connectionCount.Load() != 0 {
		t.Fatal("failed upgrade leaked connection quota")
	}
}

func TestRequestIdentityRejectsOverflow(t *testing.T) {
	for _, test := range []struct {
		name, url    string
		contextKey   string
		contextValue any
		wantUID      int64
		wantPlatform int32
	}{
		{name: "uid overflow", url: "/?uid=9223372036854775808&platform=1", wantPlatform: 1},
		{name: "uid underflow", url: "/?uid=-9223372036854775809&platform=1", wantPlatform: 1},
		{name: "platform overflow", url: "/?uid=1&platform=2147483648", wantUID: 1},
		{name: "platform underflow", url: "/?uid=1&platform=-2147483649", wantUID: 1},
		{name: "context uid overflow", url: "/?uid=1&platform=1", contextKey: WS_KEY_UID, contextValue: "9223372036854775808", wantPlatform: 1},
		{name: "context platform overflow", url: "/?uid=1&platform=1", contextKey: WS_KEY_PLATFORM, contextValue: "2147483648", wantUID: 1},
		{name: "context unsigned platform overflow", url: "/?uid=1&platform=1", contextKey: WS_KEY_PLATFORM, contextValue: uint32(1 << 31), wantUID: 1},
		{name: "valid boundaries", url: "/?uid=9223372036854775807&platform=2147483647", wantUID: 1<<63 - 1, wantPlatform: 1<<31 - 1},
	} {
		t.Run(test.name, func(t *testing.T) {
			ctx, _ := gin.CreateTestContext(httptest.NewRecorder())
			ctx.Request = httptest.NewRequest(http.MethodGet, test.url, nil)
			if test.contextKey != "" {
				ctx.Set(test.contextKey, test.contextValue)
			}
			if uid, platform := requestUserID(ctx), requestPlatform(ctx); uid != test.wantUID || platform != test.wantPlatform {
				t.Fatalf("identity=(%d,%d), want (%d,%d)", uid, platform, test.wantUID, test.wantPlatform)
			}
		})
	}
}

func TestReadLoopRejectsTrailingJSON(t *testing.T) {
	delivered := make(chan *Message, 3)
	ws := NewServerWithoutAuth(&conf.WsServer{MaxConnections: 1}, func(message *Message) { delivered <- message })
	ws.hub.Run()
	t.Cleanup(func() { shutdownTestHub(t, ws.hub) })
	server := httptest.NewServer(ws.httpServer.Handler)
	defer server.Close()
	peer, _, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(server.URL, "http")+"/ws?uid=1&platform=1", nil)
	if err != nil {
		t.Fatal(err)
	}
	defer peer.Close()
	for _, payload := range []string{
		`{"method":"CUSTOM","data":["A"]}garbage`,
		`{"method":"CUSTOM","data":["A"]}{"method":"OTHER","data":["A"]}`,
	} {
		if err := peer.WriteMessage(websocket.TextMessage, []byte(payload)); err != nil {
			t.Fatal(err)
		}
	}
	if err := peer.WriteMessage(websocket.TextMessage, WS_MSG_BUF_PING); err != nil {
		t.Fatal(err)
	}
	peer.SetReadDeadline(time.Now().Add(time.Second))
	if _, payload, err := peer.ReadMessage(); err != nil || string(payload) != METHOD_PONG {
		t.Fatalf("reader failed to continue after malformed messages: payload=%q error=%v", payload, err)
	}
	if err := peer.WriteJSON(Stream{Method: "AFTER_INVALID"}); err != nil {
		t.Fatal(err)
	}
	select {
	case message := <-delivered:
		if message.Stream.Method != "AFTER_INVALID" {
			t.Fatalf("malformed frame reached callback: %+v", message.Stream)
		}
	case <-time.After(time.Second):
		t.Fatal("reader did not dispatch valid frame after malformed JSON")
	}
}
