package ws

import (
	"sync"
	"time"
)

// heartbeatWheel 将心跳分散到不同时间槽，避免大量连接造成周期性的 CPU 和内存分配峰值。
type heartbeatWheel struct {
	hub          *Hub
	buckets      []heartbeatBucket
	tickInterval time.Duration
}

type heartbeatBucket struct {
	sync.RWMutex
	clients map[*Client]struct{}
}

func newHeartbeatWheel(hub *Hub, slots int, tickInterval time.Duration) *heartbeatWheel {
	wheel := &heartbeatWheel{
		hub:          hub,
		buckets:      make([]heartbeatBucket, slots),
		tickInterval: tickInterval,
	}
	for i := range wheel.buckets {
		wheel.buckets[i].clients = make(map[*Client]struct{})
	}
	return wheel
}

func (w *heartbeatWheel) slot(client *Client) int {
	return int(clientHash(client) % uint64(len(w.buckets)))
}

func (w *heartbeatWheel) add(client *Client) {
	bucket := &w.buckets[w.slot(client)]
	bucket.Lock()
	bucket.clients[client] = struct{}{}
	bucket.Unlock()
}

func (w *heartbeatWheel) remove(client *Client) {
	bucket := &w.buckets[w.slot(client)]
	bucket.Lock()
	delete(bucket.clients, client)
	bucket.Unlock()
}

func (w *heartbeatWheel) start() {
	w.hub.startTask(func() {
		ticker := time.NewTicker(w.tickInterval)
		defer ticker.Stop()
		for slot := 0; ; slot = (slot + 1) % len(w.buckets) {
			select {
			case <-w.hub.stop:
				return
			case <-ticker.C:
			}
			bucket := &w.buckets[slot]
			bucket.RLock()
			clients := w.hub.snapshots.borrow(len(bucket.clients))
			for client := range bucket.clients {
				clients.clients = append(clients.clients, client)
			}
			bucket.RUnlock()
			for _, client := range clients.values() {
				client.sendShared(pingMessage)
			}
			w.hub.snapshots.release(clients)
		}
	})
}
