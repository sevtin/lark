package ws

import "sync"

// clientRegistry 按身份分片，负责连接查询和快照；会话切换由 sessionManager 协调。
type clientRegistry struct {
	shards []clientShard
}

type clientShard struct {
	sync.RWMutex
	clients map[ClientKey]*Client
}

func newClientRegistry(shards int) *clientRegistry {
	r := &clientRegistry{shards: make([]clientShard, shards)}
	for i := range r.shards {
		r.shards[i].clients = make(map[ClientKey]*Client)
	}
	return r
}

func (r *clientRegistry) shard(key ClientKey) *clientShard {
	return &r.shards[key.hash()%uint64(len(r.shards))]
}

func (r *clientRegistry) load(key ClientKey) (*Client, bool) {
	shard := r.shard(key)
	shard.RLock()
	client, ok := shard.clients[key]
	shard.RUnlock()
	return client, ok
}

func (r *clientRegistry) count() int {
	total := 0
	for i := range r.shards {
		shard := &r.shards[i]
		shard.RLock()
		total += len(shard.clients)
		shard.RUnlock()
	}
	return total
}

// forEach 在注册表锁外遍历池化的分片快照。
func (r *clientRegistry) forEach(snapshots *clientSnapshots, visit func(*Client)) {
	for i := range r.shards {
		shard := &r.shards[i]
		shard.RLock()
		clients := snapshots.fromMap(shard.clients)
		shard.RUnlock()
		for _, client := range clients.values() {
			visit(client)
		}
		snapshots.release(clients)
	}
}
