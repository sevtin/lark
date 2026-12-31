package ws

import (
	"bytes"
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

func queuedMessages(client *Client) [][]byte {
	client.sendMu.Lock()
	defer client.sendMu.Unlock()
	result := make([][]byte, client.sendQueue.Len())
	for i := range result {
		result[i] = client.sendQueue.buffer[(client.sendQueue.head+i)%len(client.sendQueue.buffer)].payload
	}
	return result
}

func TestHubSendAPIsRouteMessages(t *testing.T) {
	h := newTestHub()
	first := newClient(h, nil, 1, 1)
	otherPlatform := newClient(h, nil, 1, 2)
	second := newClient(h, nil, 2, 1)
	for _, client := range []*Client{first, otherPlatform, second} {
		h.sessions.register(client)
	}
	if h.SendMessage(99, 1, []byte("missing")) != WS_CLIENT_OFFLINE {
		t.Fatal("missing client reported online")
	}
	if h.SendMessage(1, 1, []byte("direct")) != WS_SEND_MSG_SUCCESS {
		t.Fatal("direct send failed")
	}
	messages := queuedMessages(first)
	if len(messages) != 1 || !bytes.Equal(messages[0], []byte("direct")) {
		t.Fatalf("target messages = %q", messages)
	}
	if len(queuedMessages(second)) != 0 || len(queuedMessages(otherPlatform)) != 0 {
		t.Fatal("direct send reached another identity")
	}
	first.closeConnection()
	if h.SendMessage(1, 1, []byte("closed")) != WS_CLIENT_OFFLINE {
		t.Fatal("closed client reported online")
	}
}

func TestReadOverloadClosesClient(t *testing.T) {
	h := NewHub(&conf.WsServer{MaxConnections: 1, ChanServerReadMessage: 1}, nil)
	readClient := newClient(h, nil, 1, 1)
	queue := h.dispatcher.queues[int(clientHash(readClient)%uint64(len(h.dispatcher.queues)))]
	queue <- &Message{Client: readClient, Stream: &Stream{Method: "FIRST"}}
	h.dispatcher.enqueueInbound(&Message{Client: readClient, Stream: &Stream{Method: "SECOND"}})
	if !readClient.closed.Load() {
		t.Fatal("read overload left client open")
	}
}

func TestHTTPValidationErrors(t *testing.T) {
	gin.SetMode(gin.TestMode)
	tests := []struct {
		name string
		url  string
		code int32
	}{
		{name: "missing uid", url: "/ws?platform=1", code: ERROR_CODE_HTTP_UID_DOESNOT_EXIST},
		{name: "missing platform", url: "/ws?uid=1", code: ERROR_CODE_HTTP_PLATFORM_DOESNOT_EXIST},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			h := NewHub(&conf.WsServer{MaxConnections: 1}, nil)
			recorder := httptest.NewRecorder()
			context, _ := gin.CreateTestContext(recorder)
			context.Request = httptest.NewRequest(http.MethodGet, test.url, nil)
			h.handleUpgrade(context)
			var response struct {
				Code int32 `json:"code"`
			}
			if err := json.Unmarshal(recorder.Body.Bytes(), &response); err != nil {
				t.Fatalf("decode response: %v", err)
			}
			if response.Code != test.code {
				t.Fatalf("error code = %d, want %d", response.Code, test.code)
			}
		})
	}
}

func TestHTTPConnectionLimitError(t *testing.T) {
	gin.SetMode(gin.TestMode)
	h := NewHub(&conf.WsServer{MaxConnections: 1}, nil)
	h.connectionCount.Store(1)
	recorder := httptest.NewRecorder()
	context, _ := gin.CreateTestContext(recorder)
	context.Request = httptest.NewRequest(http.MethodGet, "/ws?uid=1&platform=1", nil)
	h.handleUpgrade(context)
	var response struct {
		Code int32 `json:"code"`
	}
	if err := json.Unmarshal(recorder.Body.Bytes(), &response); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if response.Code != ERROR_CODE_WS_EXCEED_MAX_CONNECTIONS {
		t.Fatalf("error code = %d, want %d", response.Code, ERROR_CODE_WS_EXCEED_MAX_CONNECTIONS)
	}
}

func TestNilServerConfigIsSafe(t *testing.T) {
	server := NewServerWithoutAuth(nil, nil)
	if server == nil || server.hub == nil || server.httpServer == nil || server.httpServer.Handler == nil {
		t.Fatal("nil config did not produce a valid server")
	}
	if server.hub.logger == nil {
		t.Fatal("server must always have an instance logger")
	}
}

func TestWServerDelegatesHubOperations(t *testing.T) {
	server := NewServerWithoutAuth(nil, nil)
	client := newClient(server.hub, nil, 1, 1)
	server.hub.sessions.register(client)
	if server.OnlineConnections() != 1 {
		t.Fatalf("server online state = %d", server.OnlineConnections())
	}
	if server.SendMessage(1, 1, []byte("direct")) != WS_SEND_MSG_SUCCESS {
		t.Fatal("server SendMessage did not delegate")
	}
}

func TestConnectionLifecycleAndTargetedDelivery(t *testing.T) {
	callbacks := make(chan *Message, 4)
	ws := NewServerWithoutAuth(&conf.WsServer{MaxConnections: 3}, func(message *Message) { callbacks <- message })
	ws.hub.Run()
	t.Cleanup(func() { shutdownTestHub(t, ws.hub) })
	server := httptest.NewServer(ws.httpServer.Handler)
	defer server.Close()
	var peers []*websocket.Conn
	for _, identity := range []string{"uid=1&platform=1", "uid=1&platform=2", "uid=2&platform=1"} {
		// 旧握手参数不再创建订阅，也不再受主题数量限制。
		url := "ws" + strings.TrimPrefix(server.URL, "http") + "/ws?" + identity + "&topics=" + strings.Repeat("unused,", 300)
		peer, _, err := websocket.DefaultDialer.Dial(url, nil)
		if err != nil {
			t.Fatal(err)
		}
		defer peer.Close()
		peers = append(peers, peer)
		if err := peer.WriteJSON(Stream{Method: "READY", Data: "unchanged"}); err != nil {
			t.Fatal(err)
		}
		select {
		case message := <-callbacks:
			if message.Stream.Method != "READY" || message.Stream.Data != "unchanged" {
				t.Fatalf("unexpected callback: %+v", message.Stream)
			}
		case <-time.After(time.Second):
			t.Fatal("inbound callback did not arrive")
		}
	}
	if ws.SendMessage(1, 1, []byte("private")) != WS_SEND_MSG_SUCCESS {
		t.Fatal("target is offline")
	}
	for i, peer := range peers {
		if err := peer.WriteMessage(websocket.TextMessage, WS_MSG_BUF_PING); err != nil {
			t.Fatal(err)
		}
		if err := peer.SetReadDeadline(time.Now().Add(time.Second)); err != nil {
			t.Fatal(err)
		}
		if i == 0 {
			_, payload, err := peer.ReadMessage()
			if err != nil || string(payload) != "private" {
				t.Fatalf("target payload=%q error=%v", payload, err)
			}
		}
		_, payload, err := peer.ReadMessage()
		if err != nil || string(payload) != METHOD_PONG {
			t.Fatalf("peer %d payload=%q error=%v", i, payload, err)
		}
	}
	if online, queued := ws.SendToUser(1, []byte("all platforms")); online != 2 || queued != 2 {
		t.Fatalf("all-platform send: online=%d queued=%d", online, queued)
	}
	for i, peer := range peers {
		if err := peer.SetReadDeadline(time.Now().Add(time.Second)); err != nil {
			t.Fatal(err)
		}
		if i < 2 {
			kind, payload, err := peer.ReadMessage()
			if err != nil || kind != websocket.TextMessage || string(payload) != "all platforms" {
				t.Fatalf("platform %d payload=%q error=%v", i+1, payload, err)
			}
			continue
		}
		if err := peer.WriteMessage(websocket.TextMessage, WS_MSG_BUF_PING); err != nil {
			t.Fatal(err)
		}
		_, payload, err := peer.ReadMessage()
		if err != nil || string(payload) != METHOD_PONG {
			t.Fatalf("another user received a private message: payload=%q error=%v", payload, err)
		}
	}
	if ws.OnlineConnections() != 3 {
		t.Fatalf("online=%d", ws.OnlineConnections())
	}
}

func TestUpgradeUsesDefaultOriginPolicy(t *testing.T) {
	for _, policy := range []string{"absent", "same host", "different host"} {
		t.Run(policy, func(t *testing.T) {
			ws := NewServerWithoutAuth(&conf.WsServer{MaxConnections: 1}, nil)
			ws.hub.Run()
			t.Cleanup(func() { shutdownTestHub(t, ws.hub) })
			server := httptest.NewServer(ws.httpServer.Handler)
			defer server.Close()
			headers := make(http.Header)
			switch policy {
			case "same host":
				headers.Set("Origin", server.URL)
			case "different host":
				headers.Set("Origin", "https://other.example")
			}
			peer, response, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(server.URL, "http")+"/ws?uid=1&platform=1", headers)
			if peer != nil {
				defer peer.Close()
			}
			if policy == "different host" {
				if err == nil || response == nil || response.StatusCode != http.StatusForbidden {
					t.Fatalf("cross-origin handshake: response=%v error=%v", response, err)
				}
				defer response.Body.Close()
				var body struct {
					Code int32 `json:"code"`
				}
				if err := json.NewDecoder(response.Body).Decode(&body); err != nil || body.Code != ERROR_CODE_HTTP_UPGRADER_FAILED {
					t.Fatalf("unexpected handshake error body: code=%d error=%v", body.Code, err)
				}
				shutdownTestHub(t, ws.hub)
				if ws.hub.connectionCount.Load() != 0 {
					t.Fatal("rejected origin retained connection quota")
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if err := peer.WriteMessage(websocket.TextMessage, WS_MSG_BUF_PING); err != nil {
				t.Fatal(err)
			}
			if err := peer.SetReadDeadline(time.Now().Add(time.Second)); err != nil {
				t.Fatal(err)
			}
			kind, payload, err := peer.ReadMessage()
			if err != nil || kind != websocket.TextMessage || string(payload) != METHOD_PONG {
				t.Fatalf("accepted connection: kind=%d payload=%q error=%v", kind, payload, err)
			}
		})
	}
}
