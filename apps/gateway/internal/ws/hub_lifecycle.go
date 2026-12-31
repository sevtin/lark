package ws

import "context"

// startTask 防止 WaitGroup.Add 与关闭时的 Wait 竞争，也涵盖关闭期间注册完成后启动的读取任务。
func (h *Hub) startTask(task func()) bool {
	if !h.admitTask() {
		return false
	}
	go func() {
		defer h.workerGroup.Done()
		task()
	}()
	return true
}

// admitTask 统一跟踪协程和同步 HTTP 升级处理，共用关闭锁，避免 Add 与 Wait 竞争。
func (h *Hub) admitTask() bool {
	h.lifecycleMu.RLock()
	defer h.lifecycleMu.RUnlock()
	if h.stopping.Load() {
		return false
	}
	h.workerGroup.Add(1)
	return true
}

// beginShutdown 仅启动一次清理，允许 HTTP 和 Hub 并行关闭。
func (h *Hub) beginShutdown() {
	h.stopOnce.Do(func() {
		h.lifecycleMu.Lock()
		h.stopping.Store(true)
		close(h.stop)
		h.lifecycleMu.Unlock()
		go h.finishShutdown()
	})
}

// finishShutdown 只在关闭接纳后运行：解除 I/O 阻塞、等待受管任务、释放队列引用。
func (h *Hub) finishShutdown() {
	h.liveConnections.Range(func(key, _ any) bool {
		key.(*Client).closeConnection()
		return true
	})
	h.sessions.forEach(func(client *Client) { client.closeConnection() })
	h.workerGroup.Wait()
	// 工作通道保持打开；所有生产者已经停止，因此只需清空剩余任务。
	drainQueue(h.registerQueue, func(c *Client) { c.closeConnection() })
	drainQueue(h.unregisterQueue, h.sessions.unregister)
	h.dispatcher.drain()
	close(h.done)
}

// Shutdown 等待连接清理和受管任务结束。回调必须自行返回，context 仅限制等待时间，无法强制终止应用代码。
func (h *Hub) Shutdown(ctx context.Context) error {
	h.beginShutdown()
	select {
	case <-h.done:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// tryEnqueue 以非阻塞方式入队，并与关闭流程同步；读锁允许不同生产者并发执行。
func tryEnqueue[T any](h *Hub, queue chan T, item T) bool {
	h.lifecycleMu.RLock()
	defer h.lifecycleMu.RUnlock()
	if h.stopping.Load() {
		return false
	}
	select {
	case queue <- item:
		return true
	default:
		return false
	}
}

func drainQueue[T any](queue chan T, consume func(T)) {
	for {
		select {
		case item := <-queue:
			consume(item)
		default:
			return
		}
	}
}

// 注册与清理使用独立工作协程，避免新连接接入阻塞断连清理。
func (h *Hub) startLifecycleWorkers() {
	for range lifecycleWorkerCount() {
		h.startTask(h.runRegistrations)
		h.startTask(h.runCleanup)
	}
}

func (h *Hub) runRegistrations() {
	for {
		select {
		case <-h.stop:
			return
		case client := <-h.registerQueue:
			h.registrations.register(client)
		}
	}
}

func (h *Hub) runCleanup() {
	for {
		select {
		case <-h.stop:
			return
		case client := <-h.unregisterQueue:
			h.sessions.unregister(client)
		}
	}
}
