package ws

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"lark/pkg/conf"

	"github.com/gorilla/websocket"
)

var benchmarkClientSink []*Client

func newTestHub() *Hub {
	return NewHub(&conf.WsServer{
		ServerId:              1,
		MaxConnections:        1024,
		ReadBufferSize:        WS_READ_BUFFER_SIZE,
		WriteBufferSize:       WS_WRITE_BUFFER_SIZE,
		MaxMessageSize:        WS_READ_MAX_MESSAGE_BUFFER_SIZE,
		ChanClientSendMessage: WS_WRITE_MAX_MESSAGE_CHAN_SIZE,
	}, func(*Message) {})
}

func TestNewHubUsesWriteBufferPool(t *testing.T) {
	h := newTestHub()
	if h.upgrader.WriteBufferPool == nil {
		t.Fatal("websocket upgrader must use a shared write buffer pool")
	}
	if h.upgrader.WriteBufferSize != WS_WRITE_BUFFER_SIZE {
		t.Fatalf("write buffer size = %d, want %d", h.upgrader.WriteBufferSize, WS_WRITE_BUFFER_SIZE)
	}
}

func TestMessageWorkerCountIsBounded(t *testing.T) {
	got := messageWorkerCount()
	if got < WS_MIN_CONSUMER_SIZE || got > WS_MAX_CONSUMER_SIZE {
		t.Fatalf("worker count = %d, want range [%d, %d]", got, WS_MIN_CONSUMER_SIZE, WS_MAX_CONSUMER_SIZE)
	}
	want := min(WS_MAX_CONSUMER_SIZE, max(WS_MIN_CONSUMER_SIZE, runtime.GOMAXPROCS(0)*WS_CONSUMERS_PER_CPU))
	if got != want {
		t.Fatalf("worker count = %d, want %d", got, want)
	}
}

func TestLifecycleWorkerCountIsBounded(t *testing.T) {
	got := lifecycleWorkerCount()
	if got < WS_MIN_LIFECYCLE_WORKER_SIZE || got > WS_MAX_LIFECYCLE_WORKER_SIZE {
		t.Fatalf("worker count = %d, want range [%d, %d]", got, WS_MIN_LIFECYCLE_WORKER_SIZE, WS_MAX_LIFECYCLE_WORKER_SIZE)
	}
}

func TestTimeoutsLeaveHeartbeatSafetyWindow(t *testing.T) {
	h := newTestHub()
	if h.settings.pingInterval >= h.settings.pongTimeout {
		t.Fatalf("ping period %s must be less than pong wait %s", h.settings.pingInterval, h.settings.pongTimeout)
	}
	if h.settings.writeTimeout >= h.settings.pongTimeout-h.settings.pingInterval {
		t.Fatalf("write timeout %s must fit inside heartbeat safety window %s", h.settings.writeTimeout, h.settings.pongTimeout-h.settings.pingInterval)
	}
	if got, want := len(h.heartbeat.buckets), int(h.settings.pingInterval/WS_HEARTBEAT_TICK); got != want {
		t.Fatalf("heartbeat slots = %d, want %d", got, want)
	}
}

func TestConnectionReservationIsStrict(t *testing.T) {
	h := newTestHub()
	h.connectionCount.Store(h.settings.maxConnections - 1)
	if !h.reserveConnection() {
		t.Fatal("last connection slot must be reservable")
	}
	if h.reserveConnection() {
		t.Fatal("connection limit must not be exceeded")
	}
	h.releaseConnection()
	if got := h.connectionCount.Load(); got != h.settings.maxConnections-1 {
		t.Fatalf("connection count = %d, want %d", got, h.settings.maxConnections-1)
	}
}

func TestClientCoalescesWakeupsAndPreservesFIFO(t *testing.T) {
	h := newTestHub()
	c := newClient(h, nil, 1, 1)
	messages := [][]byte{[]byte("one"), []byte("two"), []byte("three")}
	for _, message := range messages {
		c.Send(message)
	}
	if got := len(c.writeReady); got != 1 {
		t.Fatalf("write notifications = %d, want 1", got)
	}
	var batch [WS_WRITE_BATCH_SIZE]*outboundMessage
	if got := c.takeWriteBatch(&batch); got != len(messages) {
		t.Fatalf("batch size = %d, want %d", got, len(messages))
	}
	for i, want := range messages {
		if string(batch[i].payload) != string(want) {
			t.Fatalf("batch[%d] = %q, want %q", i, batch[i].payload, want)
		}
	}
}

func TestClientMessagesUseOneOrderedShard(t *testing.T) {
	h := newTestHub()
	client := newClient(h, nil, 42, 1)
	first := &Message{Client: client, Stream: &Stream{Method: "FIRST"}}
	second := &Message{Client: client, Stream: &Stream{Method: "SECOND"}}
	h.dispatcher.enqueueInbound(first)
	h.dispatcher.enqueueInbound(second)
	queue := h.dispatcher.queues[int(clientHash(client)%uint64(len(h.dispatcher.queues)))]
	if got := <-queue; got != first {
		t.Fatal("first client message was reordered")
	}
	if got := <-queue; got != second {
		t.Fatal("second client message was reordered")
	}
}

func TestWriterPanicIsIsolatedToClient(t *testing.T) {
	h := newTestHub()
	client := newClient(h, nil, 1, 1)
	client.Send([]byte("panic"))
	client.startWriter()
	client.signalWriter()
	deadline := time.Now().Add(time.Second)
	for !client.closed.Load() && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	if !client.closed.Load() {
		t.Fatal("panicking client must be closed")
	}
}

func TestCallbackPanicIsIsolatedToClient(t *testing.T) {
	h := NewHub(&conf.WsServer{MaxConnections: 16}, func(*Message) { panic("callback") })
	client := newClient(h, nil, 1, 1)
	h.dispatcher.dispatch(&Message{Client: client, Stream: &Stream{Method: "TEST"}})
	if !client.closed.Load() {
		t.Fatal("client whose callback panicked must be closed")
	}
}

func TestClientSnapshotIsReusableAndCleared(t *testing.T) {
	h := newTestHub()
	clients := map[ClientKey]*Client{
		newClientKey(1, 1): newClient(h, nil, 1, 1),
		newClientKey(2, 1): newClient(h, nil, 2, 1),
	}
	snapshot := h.snapshots.fromMap(clients)
	if len(snapshot.values()) != len(clients) {
		t.Fatalf("snapshot size = %d, want %d", len(snapshot.values()), len(clients))
	}
	capacity := cap(snapshot.values())
	h.snapshots.release(snapshot)
	reused := h.snapshots.fromMap(clients)
	if cap(reused.values()) < capacity {
		t.Fatalf("snapshot capacity = %d, want at least %d", cap(reused.values()), capacity)
	}
	h.snapshots.release(reused)
}

func TestRegistrySupportsConcurrentIndependentClients(t *testing.T) {
	h := newTestHub()
	// clients 是并发连接测试使用的客户端数量。
	const clients = 256
	var group sync.WaitGroup
	group.Add(clients)
	for i := 0; i < clients; i++ {
		go func(id int) {
			defer group.Done()
			client := newClient(h, nil, int64(id+1), 1)
			h.sessions.register(client)
			if !h.IsOnline(int64(id+1), 1) {
				t.Errorf("client %d unexpectedly offline", id)
			}
		}(i)
	}
	group.Wait()
	if got := h.OnlineConnections(); got != clients {
		t.Fatalf("online clients = %d, want %d", got, clients)
	}
}

func TestNewerSessionAtomicallyReplacesOlderSession(t *testing.T) {
	var callbacks atomic.Int64
	h := NewHub(&conf.WsServer{MaxConnections: 16}, func(*Message) {
		callbacks.Add(1)
	})
	oldClient := newClient(h, nil, 7, 1)
	newClient := newClient(h, nil, 7, 1)
	if newClient.sessionID <= oldClient.sessionID {
		t.Fatalf("session IDs are not monotonic: old=%d new=%d", oldClient.sessionID, newClient.sessionID)
	}
	h.sessions.register(oldClient)
	h.sessions.register(newClient)

	current, ok := h.sessions.clients.load(newClient.key)
	if !ok || current != newClient {
		t.Fatal("newer connection did not replace older connection")
	}
	if !oldClient.closed.Load() {
		t.Fatal("superseded connection was not closed immediately")
	}
	if got := callbacks.Load(); got != 0 {
		t.Fatalf("registration invoked message callbacks: %d", got)
	}
}

func TestClientWriterDeliversFIFO(t *testing.T) {
	h := newTestHub()
	accepted := make(chan *Client, 1)
	serverErrors := make(chan error, 1)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := h.upgrader.Upgrade(w, r, nil)
		if err != nil {
			serverErrors <- err
			return
		}
		client := newClient(h, conn, 1, 1)
		accepted <- client
	}))
	defer server.Close()

	url := "ws" + strings.TrimPrefix(server.URL, "http")
	peer, _, err := websocket.DefaultDialer.Dial(url, nil)
	if err != nil {
		t.Fatalf("dial websocket: %v", err)
	}
	defer peer.Close()

	var client *Client
	select {
	case client = <-accepted:
	case err = <-serverErrors:
		t.Fatalf("upgrade websocket: %v", err)
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for websocket upgrade")
	}

	messages := []string{"one", "two", "three"}
	for _, message := range messages {
		client.Send([]byte(message))
	}
	client.startWriter()
	if err = peer.SetReadDeadline(time.Now().Add(2 * time.Second)); err != nil {
		t.Fatalf("set read deadline: %v", err)
	}
	for _, want := range messages {
		kind, message, readErr := peer.ReadMessage()
		if readErr != nil {
			t.Fatalf("read websocket: %v", readErr)
		}
		if kind != websocket.TextMessage || string(message) != want {
			t.Fatalf("message = %q, want %q", message, want)
		}
	}
	client.closeConnection()
}

func TestApplicationHeartbeatProtocol(t *testing.T) {
	h := newTestHub()
	h.startLifecycleWorkers()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := h.upgrader.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		client := newClient(h, conn, 1, 1)
		client.startWriter()
		h.sessions.register(client)
	}))
	defer server.Close()

	peer, _, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(server.URL, "http"), nil)
	if err != nil {
		t.Fatalf("dial websocket: %v", err)
	}
	if err = peer.WriteMessage(websocket.TextMessage, []byte("{")); err != nil {
		t.Fatalf("write malformed message: %v", err)
	}
	if err = peer.WriteMessage(websocket.TextMessage, WS_MSG_BUF_PONG); err != nil {
		t.Fatalf("write application pong: %v", err)
	}
	if err = peer.WriteMessage(websocket.TextMessage, WS_MSG_BUF_PING); err != nil {
		t.Fatalf("write application ping: %v", err)
	}
	_ = peer.SetReadDeadline(time.Now().Add(2 * time.Second))
	_, response, err := peer.ReadMessage()
	if err != nil || !bytes.Equal(response, WS_MSG_BUF_PONG) {
		t.Fatalf("heartbeat response = %q, err=%v", response, err)
	}
	_ = peer.Close()
	deadline := time.Now().Add(2 * time.Second)
	for h.OnlineConnections() != 0 && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
}

func BenchmarkNewClient(b *testing.B) {
	h := newTestHub()
	clients := make([]*Client, b.N)
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		clients[i] = newClient(h, nil, int64(i+1), 1)
	}
	b.StopTimer()
	benchmarkClientSink = clients
}
