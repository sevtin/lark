package ws

import (
	"testing"
	"time"
)

func TestBusyClientDoesNotBlockOtherRecipients(t *testing.T) {
	for _, method := range []string{"direct"} {
		t.Run(method, func(t *testing.T) {
			h := newTestHub()
			busy := newClient(h, nil, 1, 1)
			healthy := newClient(h, nil, 2, 1)
			h.sessions.register(busy)
			h.sessions.register(healthy)
			busy.Send([]byte("existing"))
			func() {
				busy.sendMu.Lock()
				defer busy.sendMu.Unlock()
				done := make(chan struct{})
				go func() {
					defer close(done)
					switch method {
					case "direct":
						h.SendMessage(1, 1, []byte("new"))
						h.SendMessage(2, 1, []byte("new"))
					}
				}()
				select {
				case <-done:
				case <-time.After(time.Second):
					t.Fatal("busy client blocked delivery to other recipients")
				}
			}()
			var batch [WS_WRITE_BATCH_SIZE]*outboundMessage
			if n := busy.takeWriteBatch(&batch); n != 1 || string(batch[0].payload) != "existing" {
				t.Fatal("contention retained the rejected message or replaced queued data")
			}
			if n := healthy.takeWriteBatch(&batch); n != 1 || string(batch[0].payload) != "new" {
				t.Fatal("healthy client did not receive the message")
			}
			if !busy.isOnline() {
				t.Fatal("contention disconnected the client")
			}
			busy.Send([]byte("retry"))
			if n := busy.takeWriteBatch(&batch); n != 1 || string(batch[0].payload) != "retry" {
				t.Fatal("client could not resume sending after contention")
			}
		})
	}
}

func TestClientQueueFullDropsIncomingAndRecovers(t *testing.T) {
	h := newTestHub()
	h.settings.maxQueuedMessages = 1
	client := newClient(h, nil, 1, 1)
	client.Send([]byte("first"))
	client.Send([]byte("drop"))
	if !client.isOnline() {
		t.Fatal("overflow disconnected client")
	}
	var batch [WS_WRITE_BATCH_SIZE]*outboundMessage
	if n := client.takeWriteBatch(&batch); n != 1 || string(batch[0].payload) != "first" {
		t.Fatal("overflow changed previously queued data")
	}
	client.Send([]byte("retry"))
	if n := client.takeWriteBatch(&batch); n != 1 || string(batch[0].payload) != "retry" {
		t.Fatal("client could not resume sending after overflow")
	}
}

func TestWriterWakeupIsCoalesced(t *testing.T) {
	h := newTestHub()
	client := newClient(h, nil, 1, 1)
	client.Send([]byte("one"))
	client.Send([]byte("two"))
	select {
	case <-client.writeReady:
	default:
		t.Fatal("writer was not notified")
	}
	select {
	case <-client.writeReady:
		t.Fatal("duplicate writer notification was queued")
	default:
	}
}
