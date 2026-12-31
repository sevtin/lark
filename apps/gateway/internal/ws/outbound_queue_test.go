package ws

import (
	"bytes"
	"math/rand"
	"testing"
)

func TestOutboundQueueMatchesFIFO(t *testing.T) {
	// 覆盖非 2 的幂的容量上限，以及跨多个写入批次的队列深度。
	for _, limit := range []int{1, 3, 8, 17, 63, 256} {
		var queue outboundQueue
		var want []*outboundMessage
		random := rand.New(rand.NewSource(int64(limit)))
		for step := 0; step < 5000; step++ {
			if random.Intn(3) != 0 {
				message := newOutboundMessage([]byte{byte(step)})
				accepted := len(want) < limit
				if queue.Push(message, limit) != accepted {
					t.Fatalf("limit=%d step=%d: incorrect admission", limit, step)
				}
				if accepted {
					want = append(want, message)
				}
			} else {
				batch := make([]*outboundMessage, random.Intn(WS_WRITE_BATCH_SIZE+1))
				n := min(len(want), len(batch))
				if got := queue.PopBatch(batch); got != n {
					t.Fatalf("limit=%d step=%d: popped=%d want=%d", limit, step, got, n)
				}
				for i := range n {
					if batch[i] != want[i] {
						t.Fatalf("limit=%d step=%d: FIFO order changed", limit, step)
					}
				}
				want = want[n:]
			}
			if queue.Len() != len(want) || len(queue.buffer) > limit {
				t.Fatalf("limit=%d step=%d: invalid size or capacity", limit, step)
			}
			retained := 0
			for _, message := range queue.buffer {
				if message != nil {
					retained++
				}
			}
			if retained != len(want) {
				t.Fatalf("limit=%d step=%d: consumed slots retain messages", limit, step)
			}
		}
	}
}

func TestOutboundQueueRelease(t *testing.T) {
	var queue outboundQueue
	message := newOutboundMessage([]byte("payload"))
	if queue.buffer != nil {
		t.Fatal("empty queue allocated storage")
	}
	queue.Push(message, 8)
	if len(queue.buffer) != 1 {
		t.Fatal("first message allocated more than one slot")
	}
	queue.Release()
	if queue.buffer != nil || queue.Len() != 0 || queue.head != 0 {
		t.Fatal("Release retained storage or queue state")
	}
	if !queue.Push(message, 1) {
		t.Fatal("released queue could not be reused")
	}
	var batch [1]*outboundMessage
	if queue.PopBatch(batch[:]) != 1 || batch[0] != message {
		t.Fatal("released queue lost a new message")
	}
}

func TestOutboundQueueGrowsAfterWrap(t *testing.T) {
	// limit 是出站队列批量弹出测试使用的条数上限。
	const limit = 19
	var queue outboundQueue
	messages := make([]*outboundMessage, limit+3)
	for i := range messages {
		messages[i] = newOutboundMessage([]byte{byte(i)})
	}
	for _, message := range messages[:8] {
		queue.Push(message, limit)
	}
	var prefix [3]*outboundMessage
	queue.PopBatch(prefix[:])
	// 填满已回绕的缓冲区后扩容两次，覆盖恰好达到容量上限的情况。
	for _, message := range messages[8:] {
		if !queue.Push(message, limit) {
			t.Fatal("queue rejected a message below its limit")
		}
	}
	if queue.Push(messages[0], limit) || len(queue.buffer) != limit {
		t.Fatal("queue did not enforce the non-power-of-two limit")
	}
	batch := make([]*outboundMessage, limit)
	if queue.PopBatch(batch) != limit {
		t.Fatal("queue lost messages while growing")
	}
	for i, message := range batch {
		if message != messages[i+3] {
			t.Fatal("growth changed the order of a wrapped queue")
		}
	}
}

func TestClientWriteBatchPreservesOrderAcrossWrap(t *testing.T) {
	h := newTestHub()
	h.settings.maxQueuedMessages = WS_WRITE_BATCH_SIZE*2 + 3
	client := newClient(h, nil, 1, 1)
	var want [][]byte
	var batch [WS_WRITE_BATCH_SIZE]*outboundMessage
	for round := 0; round < 10; round++ {
		for client.sendQueue.Len() < h.settings.maxQueuedMessages {
			payload := []byte{byte(round), byte(len(want))}
			client.Send(payload)
			want = append(want, payload)
		}
		n := client.takeWriteBatch(&batch)
		for i := range n {
			if !bytes.Equal(batch[i].payload, want[i]) {
				t.Fatal("client batch changed FIFO order")
			}
		}
		want = want[n:]
		if client.queuedBytes != int64(len(want)*2) {
			t.Fatal("wrapped queue lost byte accounting")
		}
	}
	client.closeConnection()
	client.takeWriteBatch(&batch)
	if client.sendQueue.buffer != nil || client.queuedBytes != 0 {
		t.Fatal("closed client retained a wrapped queue")
	}
}

func FuzzOutboundQueueOperations(f *testing.F) {
	f.Add(uint8(0), []byte{0, 1, 4, 5, 6, 0, 7, 0, 4})
	f.Add(uint8(18), bytes.Repeat([]byte{0, 1, 2, 3, 4}, 32))
	f.Add(uint8(255), bytes.Repeat([]byte{0, 1, 2, 3}, 80))
	f.Fuzz(func(t *testing.T, configuredLimit uint8, operations []byte) {
		limit := int(configuredLimit) + 1
		var queue outboundQueue
		var want []*outboundMessage
		for _, operation := range operations[:min(len(operations), 4096)] {
			switch operation % 8 {
			case 0, 1, 2, 3:
				message := newOutboundMessage([]byte{operation})
				accepted := len(want) < limit
				if queue.Push(message, limit) != accepted {
					t.Fatal("incorrect queue admission")
				}
				if accepted {
					want = append(want, message)
				}
			case 4, 5:
				var batch [WS_WRITE_BATCH_SIZE + 1]*outboundMessage
				// 覆盖空目标切片和批次大于队列的情况。
				capacity := int(operation) % len(batch)
				n := min(capacity, len(want))
				if queue.PopBatch(batch[:capacity]) != n {
					t.Fatal("incorrect batch size")
				}
				for i := range n {
					if batch[i] != want[i] {
						t.Fatal("incorrect FIFO order")
					}
				}
				want = want[n:]
			case 6, 7:
				queue.Release()
				want = nil
				if queue.buffer != nil {
					t.Fatal("Release retained storage")
				}
			}
			if queue.Len() != len(want) || len(queue.buffer) > limit {
				t.Fatal("invalid queue size or capacity")
			}
			retained := 0
			for _, message := range queue.buffer {
				if message != nil {
					retained++
				}
			}
			if retained != len(want) {
				t.Fatal("queue retained consumed messages")
			}
			for i, message := range want {
				if queue.buffer[(queue.head+i)%len(queue.buffer)] != message {
					t.Fatal("queue contents differ from FIFO model")
				}
			}
		}
	})
}
