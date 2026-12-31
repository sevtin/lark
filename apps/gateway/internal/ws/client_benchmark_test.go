package ws

import (
	"fmt"
	"testing"
)

// BenchmarkClientWriteBatch 测量持续积压时的队列周转性能，不计网络 I/O 和载荷分配。
func BenchmarkClientWriteBatch(b *testing.B) {
	for _, depth := range []int{16, 256, 4096} {
		b.Run(fmt.Sprintf("pending_%d", depth), func(b *testing.B) {
			h := newTestHub()
			h.settings.maxQueuedMessages = depth + WS_WRITE_BATCH_SIZE
			client := newClient(h, nil, 1, 1)
			message := newOutboundMessage([]byte("payload"))
			for range depth {
				client.sendShared(message)
			}
			var batch [WS_WRITE_BATCH_SIZE]*outboundMessage
			b.ReportAllocs()
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				n := client.takeWriteBatch(&batch)
				for range n {
					client.sendShared(message)
				}
			}
		})
	}
}

func BenchmarkClientSend(b *testing.B) {
	for _, state := range []string{"accepted", "full", "oversized", "busy"} {
		b.Run(state, func(b *testing.B) {
			h := newTestHub()
			h.settings.maxQueuedMessages = 1
			client := newClient(h, nil, 1, 1)
			payload := []byte("payload")
			client.Send(payload)
			var batch [WS_WRITE_BATCH_SIZE]*outboundMessage
			switch state {
			case "accepted":
				client.takeWriteBatch(&batch)
			case "oversized":
				h.settings.maxQueuedBytes = 1
			case "busy":
				client.sendMu.Lock()
				defer client.sendMu.Unlock()
			}
			b.ReportAllocs()
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				client.Send(payload)
				if state == "accepted" {
					client.takeWriteBatch(&batch)
				}
			}
		})
	}
}
