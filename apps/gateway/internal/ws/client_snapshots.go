package ws

import "sync"

// clientSnapshots 管理心跳和连接清理用的临时切片；调用方遍历后应释放快照，避免池中残留已断开的客户端。
type clientSnapshots struct{ pool sync.Pool }

// clientSnapshot 的指针进出 sync.Pool，避免切片转为 interface{} 时反复分配切片头。
// 归还后禁止继续访问；同一快照只能由借用方释放一次。
type clientSnapshot struct{ clients []*Client }

func (s *clientSnapshot) values() []*Client {
	if s == nil {
		return nil
	}
	return s.clients
}

func (p *clientSnapshots) fromMap(clients map[ClientKey]*Client) *clientSnapshot {
	if len(clients) == 0 {
		return nil
	}
	snapshot := p.borrow(len(clients))
	for _, client := range clients {
		snapshot.clients = append(snapshot.clients, client)
	}
	return snapshot
}

func (p *clientSnapshots) borrow(size int) *clientSnapshot {
	if size == 0 {
		return nil
	}
	var snapshot *clientSnapshot
	if pooled := p.pool.Get(); pooled != nil {
		snapshot = pooled.(*clientSnapshot)
	} else {
		snapshot = new(clientSnapshot)
	}
	if cap(snapshot.clients) < size {
		snapshot.clients = make([]*Client, 0, size)
	}
	return snapshot
}

func (p *clientSnapshots) release(snapshot *clientSnapshot) {
	if snapshot == nil {
		return
	}
	clear(snapshot.clients)
	snapshot.clients = snapshot.clients[:0]
	p.pool.Put(snapshot)
}
