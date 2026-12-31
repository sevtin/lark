package ws

import "sync"

// registrationScheduler 合并同一身份的并发注册。
// 每个活跃身份仅保留最新的待注册会话；连接清理在调度锁外执行。
type registrationScheduler struct {
	hub     *Hub
	mu      sync.Mutex
	pending map[ClientKey]*Client // nil 表示正在注册，且无待替换会话
}

func newRegistrationScheduler(h *Hub) *registrationScheduler {
	return &registrationScheduler{hub: h, pending: make(map[ClientKey]*Client)}
}

func (s *registrationScheduler) register(client *Client) {
	if client == nil {
		return
	}
	discarded, queued := s.schedule(client)
	if queued {
		if discarded != nil {
			discarded.kick()
		}
		return
	}
	defer s.finish(client.key)
	s.hub.sessions.register(client)
}

// schedule 在锁内选择最新待注册会话；踢连接始终由调用方在锁外执行。
func (s *registrationScheduler) schedule(client *Client) (discarded *Client, queued bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if previous, active := s.pending[client.key]; active {
		discarded = previous
		if previous == nil || client.sessionID > previous.sessionID {
			s.pending[client.key] = client
		} else {
			discarded = client
		}
		return discarded, true
	}
	s.pending[client.key] = nil
	return nil, false
}

// finish 释放身份的注册执行权，并把最后一个待替换会话交回注册队列。
func (s *registrationScheduler) finish(key ClientKey) {
	s.mu.Lock()
	next := s.pending[key]
	delete(s.pending, key)
	s.mu.Unlock()
	if next != nil && !tryEnqueue(s.hub, s.hub.registerQueue, next) {
		next.closeConnection()
	}
}
