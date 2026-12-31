package ws

// sessionManager 管理在线身份。注册表分片锁串行处理会话替换和移除；
// 注册调度器串行处理同一身份的注册。
type sessionManager struct {
	hub     *Hub
	clients *clientRegistry
}

func newSessionManager(hub *Hub) *sessionManager {
	return &sessionManager{
		hub:     hub,
		clients: newClientRegistry(WS_REGISTRY_SHARDS),
	}
}

func (s *sessionManager) load(key ClientKey) (*Client, bool) {
	return s.clients.load(key)
}

func (s *sessionManager) count() int {
	return s.clients.count()
}

// forEach 在注册表锁外遍历分片快照，允许发送和关闭流程安全更新成员关系，不保证全局快照一致性。
func (s *sessionManager) forEach(visit func(*Client)) {
	s.clients.forEach(&s.hub.snapshots, visit)
}

// register 由 registrationScheduler 调用；同一身份串行注册。
func (s *sessionManager) register(client *Client) {
	h := s.hub
	if client == nil {
		return
	}
	if h.stopping.Load() {
		client.closeConnection()
		return
	}
	if !client.isOnline() {
		return
	}

	previousClient, activated, superseded := s.activate(client)
	if !activated {
		if superseded {
			client.kick()
		}
		return
	}
	if previousClient != nil {
		previousClient.kick()
	}
	if !s.isCurrent(client) {
		return
	}

	if h.stopping.Load() {
		client.closeConnection()
		return
	}
	if client.conn != nil && client.isOnline() {
		client.startReader()
	}
}

// activate 在身份分片锁内原子完成“新会话入索引、心跳迁移”。
// 返回后再执行踢旧连接，避免在注册表锁内运行外部或网络逻辑。
func (s *sessionManager) activate(client *Client) (previousClient *Client, activated, superseded bool) {
	h := s.hub
	shard := s.clients.shard(client.key)
	shard.Lock()
	defer shard.Unlock()

	previousClient, exists := shard.clients[client.key]
	if exists && !previousClient.closed.Load() && client.sessionID <= previousClient.sessionID {
		return nil, false, true
	}

	if exists {
		h.heartbeat.remove(previousClient)
	}
	shard.clients[client.key] = client
	h.heartbeat.add(client)

	// 连接可能在等待身份锁期间断开。恢复旧会话，避免留下离线索引。
	if client.closed.Load() {
		delete(shard.clients, client.key)
		h.heartbeat.remove(client)
		if exists && !previousClient.closed.Load() {
			shard.clients[previousClient.key] = previousClient
			h.heartbeat.add(previousClient)
		}
		return nil, false, false
	}
	return previousClient, true, false
}

func (s *sessionManager) isCurrent(client *Client) bool {
	current, active := s.clients.load(client.key)
	return active && current == client && client.isOnline()
}

func (s *sessionManager) unregister(client *Client) {
	h := s.hub
	if client == nil {
		return
	}
	client.sendMu.Lock()
	client.discardPendingLocked()
	client.sendMu.Unlock()
	shard := s.clients.shard(client.key)
	shard.Lock()
	registeredClient := shard.clients[client.key]
	if client == registeredClient {
		delete(shard.clients, client.key)
		h.heartbeat.remove(client)
	}
	shard.Unlock()
}
