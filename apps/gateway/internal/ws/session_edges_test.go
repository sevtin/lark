package ws

import (
	"testing"

	"lark/pkg/conf"
)

func TestActivationRollsBackDisconnectedCandidate(t *testing.T) {
	for _, previousState := range []string{"missing", "online", "closed"} {
		t.Run(previousState, func(t *testing.T) {
			h := newTestHub()
			t.Cleanup(func() { shutdownTestHub(t, h) })
			var previous *Client
			if previousState != "missing" {
				previous = newClient(h, nil, 1, 1)
				h.sessions.register(previous)
				if previousState == "closed" {
					previous.closeConnection()
				}
			}
			candidate := newClient(h, nil, 1, 1)
			candidate.closeConnection()
			// 模拟 register 的在线检查之后、activate 获得身份锁之前发生断连。
			old, activated, superseded := h.sessions.activate(candidate)
			if activated || superseded || old != nil {
				t.Fatal("disconnected candidate was activated")
			}
			current, exists := h.sessions.load(candidate.key)
			if previousState == "online" {
				if !exists || current != previous || !previous.isOnline() {
					t.Fatal("failed activation did not restore live session")
				}
			} else {
				if exists {
					t.Fatal("failed activation left an offline identity indexed")
				}
			}
			bucket := &h.heartbeat.buckets[h.heartbeat.slot(candidate)]
			bucket.RLock()
			_, candidateScheduled := bucket.clients[candidate]
			_, previousScheduled := bucket.clients[previous]
			bucket.RUnlock()
			if candidateScheduled || previousScheduled != (previousState == "online") {
				t.Fatal("failed activation left incorrect heartbeat memberships")
			}
		})
	}
}

func TestStaleRegistrationCannotKickCurrentSession(t *testing.T) {
	callbacks := 0
	h := NewHub(&conf.WsServer{MaxConnections: 4}, func(*Message) { callbacks++ })
	t.Cleanup(func() { shutdownTestHub(t, h) })
	stale := newClient(h, nil, 1, 1)
	current := newClient(h, nil, 1, 1)
	h.registrations.register(current)
	h.registrations.register(stale)
	h.sessions.unregister(stale)
	if !stale.closed.Load() || !current.isOnline() || !h.sessions.isCurrent(current) || callbacks != 0 {
		t.Fatalf("stale registration affected current session: callbacks=%d", callbacks)
	}
}

func TestInactiveRegistrationAndNilMessagesAreIgnored(t *testing.T) {
	callbacks := 0
	h := NewHub(&conf.WsServer{MaxConnections: 4}, func(*Message) { callbacks++ })
	t.Cleanup(func() { shutdownTestHub(t, h) })
	h.registrations.register(nil)
	h.sessions.register(nil)
	h.sessions.unregister(nil)
	client := newClient(h, nil, 1, 1)
	client.closeConnection()
	h.sessions.register(client)
	for _, message := range []*Message{nil, {}, {Client: client}, {Client: client, Stream: &Stream{Method: "CUSTOM"}}} {
		h.dispatcher.dispatch(message)
	}
	h.dispatcher.enqueueInbound(nil)
	h.dispatcher.enqueueInbound(&Message{Stream: &Stream{Method: "CUSTOM"}})
	if callbacks != 0 || h.OnlineConnections() != 0 {
		t.Fatal("invalid message or inactive registration changed hub state")
	}
	shutdownTestHub(t, h)
	late := newClient(h, nil, 2, 1)
	h.sessions.register(late)
	if !late.closed.Load() {
		t.Fatal("registration after shutdown left session active")
	}
}
