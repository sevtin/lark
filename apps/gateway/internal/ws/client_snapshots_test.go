package ws

import (
	"fmt"
	"testing"
)

func TestClientSnapshotsReleaseReferences(t *testing.T) {
	var snapshots clientSnapshots
	clients := map[ClientKey]*Client{
		newClientKey(1, 1): {},
		newClientKey(2, 1): {},
	}
	first := snapshots.fromMap(clients)
	second := snapshots.fromMap(clients)
	if first == second || len(first.values()) != 2 || len(second.values()) != 2 {
		t.Fatal("active snapshots shared storage or lost recipients")
	}
	storage := first.values()
	snapshots.release(first)
	for _, client := range storage {
		if client != nil {
			t.Fatal("released snapshot retained a client reference")
		}
	}
	if len(second.values()) != 2 || second.values()[0] == nil {
		t.Fatal("releasing a snapshot modified another active snapshot")
	}
	snapshots.release(second)
	if empty := snapshots.fromMap(nil); empty != nil || len(empty.values()) != 0 {
		t.Fatal("empty registry borrowed snapshot storage")
	}
	snapshots.release(nil)
}

func BenchmarkClientSnapshots(b *testing.B) {
	for _, size := range []int{0, 1, 32, 10_000} {
		b.Run(fmt.Sprintf("recipients_%d", size), func(b *testing.B) {
			var snapshots clientSnapshots
			clients := make(map[ClientKey]*Client, size)
			for i := range size {
				clients[newClientKey(int64(i), 1)] = &Client{}
			}
			snapshots.release(snapshots.fromMap(clients))
			b.ReportAllocs()
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				snapshot := snapshots.fromMap(clients)
				snapshots.release(snapshot)
			}
		})
	}
}
