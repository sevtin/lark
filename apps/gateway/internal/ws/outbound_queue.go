package ws

// outboundQueue 是按需分配、有界的先进先出环形队列，保存不可变消息指针，由所属 Client 的 sendMu 保护。
// 仅扩容时搬移待发消息，出队开销取决于批次大小而非积压量；消费后清空槽位以便回收载荷。
type outboundQueue struct {
	buffer []*outboundMessage
	head   int
	size   int
}

func (q *outboundQueue) Len() int { return q.size }

// Push 按几何级数扩容，最大容量为 limit；排空后保留容量，减少连接忙闲切换时的反复分配。
func (q *outboundQueue) Push(message *outboundMessage, limit int) bool {
	if q.size >= limit {
		return false
	}
	if q.size == len(q.buffer) {
		capacity := min(limit, max(1, len(q.buffer)*2))
		buffer := make([]*outboundMessage, capacity)
		first := copy(buffer, q.buffer[q.head:])
		copy(buffer[first:], q.buffer[:q.head])
		q.buffer = buffer
		q.head = 0
	}
	tail := q.head + q.size
	if tail >= len(q.buffer) {
		tail -= len(q.buffer)
	}
	q.buffer[tail] = message
	q.size++
	return true
}

// PopBatch 按先进先出顺序移交最多 len(dst) 个指针，不保留已移交消息的引用，也不修改 dst 的未用部分。
func (q *outboundQueue) PopBatch(dst []*outboundMessage) int {
	n := min(q.size, len(dst))
	if n == 0 {
		return 0
	}
	first := min(n, len(q.buffer)-q.head)
	copy(dst[:first], q.buffer[q.head:q.head+first])
	clear(q.buffer[q.head : q.head+first])
	copy(dst[first:n], q.buffer[:n-first])
	clear(q.buffer[:n-first])
	q.size -= n
	q.head += n
	if q.head >= len(q.buffer) {
		q.head -= len(q.buffer)
	}
	if q.size == 0 {
		q.head = 0
	}
	return n
}

// Release 在连接清理时同时释放存储空间。
func (q *outboundQueue) Release() { *q = outboundQueue{} }
