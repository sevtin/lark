package ws

import "runtime/debug"

// messageDispatcher 管理有序接收队列和应用回调；按身份分配工作协程，保证每个客户端的消息顺序。
type messageDispatcher struct {
	hub      *Hub
	queues   []chan *Message
	callback MessageCallback
}

func newMessageDispatcher(hub *Hub, callback MessageCallback, capacity, workers int) *messageDispatcher {
	d := &messageDispatcher{hub: hub, callback: callback, queues: make([]chan *Message, workers)}
	perWorker := max(1, (capacity+workers-1)/workers)
	for i := range d.queues {
		d.queues[i] = make(chan *Message, perWorker)
	}
	return d
}

func (d *messageDispatcher) enqueueInbound(message *Message) {
	h := d.hub
	if message == nil || message.Client == nil {
		return
	}
	queue := d.queues[int(clientHash(message.Client)%uint64(len(d.queues)))]
	if !tryEnqueue(h, queue, message) {
		message.Client.closeConnection()
	}
}

func (d *messageDispatcher) start() {
	for _, queue := range d.queues {
		d.hub.startTask(func() {
			for {
				select {
				case <-d.hub.stop:
					return
				case message := <-queue:
					d.dispatch(message)
				}
			}
		})
	}
}

// drain 在工作协程退出且停止入队后释放排队消息。
func (d *messageDispatcher) drain() {
	for _, queue := range d.queues {
		drainQueue(queue, func(*Message) {})
	}
}

func (d *messageDispatcher) dispatch(message *Message) {
	h := d.hub
	defer func() {
		if recovered := recover(); recovered != nil {
			h.logger.Error("websocket message handler panic:", recovered, string(debug.Stack()))
			if message != nil && message.Client != nil {
				message.Client.closeConnection()
			}
		}
	}()
	if message == nil || message.Stream == nil || (message.Client != nil && !message.Client.isOnline()) || h.stopping.Load() || d.callback == nil {
		return
	}
	d.callback(message)
}
