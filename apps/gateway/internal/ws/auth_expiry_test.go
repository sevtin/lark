package ws

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"

	"lark/pkg/common/xjwt"
	"lark/pkg/conf"
	"lark/pkg/xhttp"
)

func TestTokenExpiryRejectsNewHandshakeButKeepsEstablishedConnection(t *testing.T) {
	// 使用独立测试密钥和短期合法凭证，不修改生产签发的一小时期限或系统时钟。
	key := []byte("ws-expiry-test01")
	manager, err := xjwt.NewWsTokenManager(key)
	if err != nil {
		t.Fatal(err)
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		t.Fatal(err)
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		t.Fatal(err)
	}
	expires := time.Now().Add(2 * time.Second).Unix()
	claims, err := json.Marshal(map[string]any{"uid": "101", "platform": 5, "expire": expires})
	if err != nil {
		t.Fatal(err)
	}
	nonce := make([]byte, aead.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		t.Fatal(err)
	}
	token := base64.RawURLEncoding.EncodeToString(aead.Seal(nonce, nonce, claims, []byte("chatly.ws.v1")))
	server := NewServer(&conf.WsServer{MaxConnections: 16}, nil, manager)
	server.hub.startLifecycleWorkers()
	defer shutdownTestHub(t, server.hub)
	httpServer := httptest.NewServer(server.httpServer.Handler)
	defer httpServer.Close()
	url := "ws" + strings.TrimPrefix(httpServer.URL, "http") + "/ws?token=" + token
	connection, _, err := websocket.DefaultDialer.Dial(url, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer connection.Close()
	time.Sleep(time.Until(time.Unix(expires, 0).Add(50 * time.Millisecond)))
	if err := connection.SetReadDeadline(time.Now().Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	if err := connection.WriteMessage(websocket.TextMessage, []byte(METHOD_PING)); err != nil {
		t.Fatal(err)
	}
	_, payload, err := connection.ReadMessage()
	if err != nil || string(payload) != METHOD_PONG {
		t.Fatalf("established connection stopped at credential expiry: %q, %v", payload, err)
	}
	newConnection, response, err := websocket.DefaultDialer.Dial(url, nil)
	if newConnection != nil {
		_ = newConnection.Close()
	}
	if err == nil || response == nil {
		t.Fatal("expired credential was not rejected during a new handshake")
	}
	defer response.Body.Close()
	var result struct {
		Code int `json:"code"`
	}
	if err := json.NewDecoder(response.Body).Decode(&result); err != nil {
		t.Fatal(err)
	}
	if result.Code != xhttp.ERROR_CODE_HTTP_TOKEN_ERR {
		t.Fatalf("expired credential returned code %d", result.Code)
	}
}
