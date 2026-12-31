package ws

import (
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/gorilla/websocket"
)

func TestInboundFramesKeepOrderAndIgnoreEmptyPayloads(t *testing.T) {
	h, client, peer := pendingKickClient(t, time.Second)
	delivered := make(chan *Message, 4)
	h.dispatcher.callback = func(m *Message) { delivered <- m }
	h.Run()
	client.startWriter()
	h.sessions.register(client)
	for _, payload := range [][]byte{nil, []byte("BAD"), []byte(`{"method":"CUSTOM","data":1}`), []byte(`{"method":"CUSTOM","data":2}`)} {
		if err := peer.WriteMessage(websocket.TextMessage, payload); err != nil {
			t.Fatal(err)
		}
	}
	for _, want := range []string{"1", "2"} {
		select {
		case message := <-delivered:
			number, ok := message.Stream.Data.(json.Number)
			if message.Client != client || message.Stream.Method != "CUSTOM" || !ok || number.String() != want {
				t.Fatalf("incorrect inbound dispatch: %#v", message.Stream)
			}
		case <-time.After(time.Second):
			t.Fatal("valid message was lost after malformed frame")
		}
	}
	if err := peer.WriteMessage(websocket.TextMessage, []byte(METHOD_CLOSE)); err != nil {
		t.Fatal(err)
	}
	_ = peer.SetReadDeadline(time.Now().Add(time.Second))
	_, _, err := peer.ReadMessage()
	if err == nil {
		t.Fatal("application CLOSE did not close connection")
	}
	if timeout, ok := err.(net.Error); ok && timeout.Timeout() {
		t.Fatal("application CLOSE did not release socket")
	}
	shutdownTestHub(t, h)
	if len(delivered) != 0 {
		t.Fatal("empty, malformed or control frame was dispatched to application")
	}
}

func TestReadLimitClosesOversizedFrameBeforeDispatch(t *testing.T) {
	h, client, peer := pendingKickClient(t, time.Second)
	h.settings.maxMessageSize = 32
	client.startReader()
	if err := peer.WriteMessage(websocket.TextMessage, []byte(strings.Repeat("x", 64))); err != nil {
		t.Fatal(err)
	}
	_ = peer.SetReadDeadline(time.Now().Add(time.Second))
	_, _, err := peer.ReadMessage()
	var closeError *websocket.CloseError
	if !errors.As(err, &closeError) || closeError.Code != websocket.CloseMessageTooBig {
		t.Fatalf("oversized frame close = %v, want 1009", err)
	}
	shutdownTestHub(t, h)
	for _, queue := range h.dispatcher.queues {
		if len(queue) != 0 {
			t.Fatal("oversized payload reached dispatcher")
		}
	}
}

func TestNativePongDoesNotInterruptDispatch(t *testing.T) {
	h, client, peer := pendingKickClient(t, time.Second)
	h.settings.pongTimeout = time.Second
	client.startReader()
	// PONG 必须由 readLoop 的 Gorilla 控制帧处理器消费；随后有效业务帧证明读取仍可继续。
	if err := peer.WriteControl(websocket.PongMessage, nil, time.Now().Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	if err := peer.WriteMessage(websocket.TextMessage, []byte(`{"method":"CUSTOM","data":"alive"}`)); err != nil {
		t.Fatal(err)
	}
	queue := h.dispatcher.queues[int(clientHash(client)%uint64(len(h.dispatcher.queues)))]
	select {
	case message := <-queue:
		if message.Stream.Data != "alive" || client.closed.Load() {
			t.Fatal("native pong interrupted reader")
		}
	case <-time.After(time.Second):
		t.Fatal("native pong prevented subsequent dispatch")
	}
}

type failingWriteConn struct {
	net.Conn
	fail atomic.Bool
}

var errInjectedWrite = errors.New("injected transport write failure")

func (c *failingWriteConn) Write(payload []byte) (int, error) {
	if c.fail.Load() {
		return 0, errInjectedWrite
	}
	return c.Conn.Write(payload)
}

type failingWriteListener struct {
	net.Listener
	accepted chan *failingWriteConn
}

func (l *failingWriteListener) Accept() (net.Conn, error) {
	conn, err := l.Listener.Accept()
	if err != nil {
		return nil, err
	}
	wrapped := &failingWriteConn{Conn: conn}
	l.accepted <- wrapped
	return wrapped, nil
}

func TestTransportWriteFailureCleansUp(t *testing.T) {
	for _, shared := range []bool{false, true} {
		t.Run(map[bool]string{false: "direct", true: "prepared"}[shared], func(t *testing.T) {
			h := newTestHub()
			t.Cleanup(func() { shutdownTestHub(t, h) })
			accepted := make(chan *Client, 1)
			server := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				conn, err := h.upgrader.Upgrade(w, r, nil)
				if err != nil {
					return
				}
				client := newClient(h, conn, 1, 1)
				h.liveConnections.Store(client, struct{}{})
				client.startWriter()
				accepted <- client
			}))
			listener := &failingWriteListener{Listener: server.Listener, accepted: make(chan *failingWriteConn, 1)}
			server.Listener = listener
			server.Start()
			defer server.Close()
			peer, _, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(server.URL, "http"), nil)
			if err != nil {
				t.Fatal(err)
			}
			defer peer.Close()
			client, transport := <-accepted, <-listener.accepted
			transport.fail.Store(true)
			if shared {
				client.sendShared(newSharedOutboundMessage([]byte("fail")))
			} else {
				client.Send([]byte("fail"))
			}
			_ = peer.SetReadDeadline(time.Now().Add(time.Second))
			if _, _, err := peer.ReadMessage(); err == nil {
				t.Fatal("failed writer left peer connected")
			}
			shutdownTestHub(t, h)
			if !client.closed.Load() || client.sendQueue.Len() != 0 || client.queuedBytes != 0 {
				t.Fatal("write failure did not release client and queued payloads")
			}
		})
	}
}

func TestAuthenticatedIdentityTakesPrecedenceOverQuery(t *testing.T) {
	for _, test := range []struct {
		name          string
		uid, platform any
		wantUID       int64
		wantPlatform  int32
	}{
		{"native", int64(42), uint32(2), 42, 2},
		{"strings", "43", "3", 43, 3},
		{"signed platform", int64(44), int32(4), 44, 4},
		{"invalid uid type", float64(42), uint32(2), 0, 2},
		{"nil context", nil, nil, 0, 0},
		{"invalid platform type", int64(42), float64(2), 42, 0},
	} {
		t.Run(test.name, func(t *testing.T) {
			ctx, _ := gin.CreateTestContext(httptest.NewRecorder())
			ctx.Request = httptest.NewRequest(http.MethodGet, "/ws?uid=999&platform=999", nil)
			ctx.Set(WS_KEY_UID, test.uid)
			ctx.Set(WS_KEY_PLATFORM, test.platform)
			if uid, platform := requestUserID(ctx), requestPlatform(ctx); uid != test.wantUID || platform != test.wantPlatform {
				t.Fatalf("context identity=(%d,%d), want (%d,%d)", uid, platform, test.wantUID, test.wantPlatform)
			}
		})
	}
}

func TestSharedFramePreparationIsConcurrentAndImmutable(t *testing.T) {
	message := newSharedOutboundMessage([]byte("shared"))
	frames := make(chan *websocket.PreparedMessage, 32)
	var workers sync.WaitGroup
	for range cap(frames) {
		workers.Add(1)
		go func() { defer workers.Done(); frames <- message.frame() }()
	}
	workers.Wait()
	close(frames)
	want := message.frame()
	for frame := range frames {
		if frame == nil || frame != want {
			t.Fatal("concurrent writers prepared different shared frames")
		}
	}
	if string(message.payload) != "shared" || newOutboundMessage([]byte("private")).frame() != nil {
		t.Fatal("frame preparation mutated payload or prepared a private frame")
	}
}
