package seqb

import (
	"context"
	"fmt"
	"os"
	"testing"
)

func TestClusterConversationRouting(t *testing.T) {
	if os.Getenv("SEQ_CLUSTER_ADDRS") == "" {
		t.Skip("set SEQ_CLUSTER_ADDRS for real Cluster tests")
	}
	a := testAllocator(t, testConfig(t, ModeFast))
	servers := make(map[string]bool)
	for i := 0; i < 32; i++ {
		id := fmt.Sprintf("cluster-chat-%d", i)
		serverID := testServerID(t, a, id)
		servers[serverID] = true
		if err := a.Warm(context.Background(), testID(id)); err != nil {
			t.Fatal(err)
		}
		r, err := a.Allocate(context.Background(), testID(id), 3)
		if err != nil || r != (Range{1, 3}) {
			t.Fatalf("route %s: %+v %v", id, r, err)
		}
	}
	if len(servers) < 2 {
		t.Fatalf("routing exercised only %d primary nodes", len(servers))
	}
	t.Logf("validated independent conversations across %d primary nodes", len(servers))
}
