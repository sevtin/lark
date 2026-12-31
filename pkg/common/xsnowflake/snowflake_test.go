package xsnowflake

import (
	"strconv"
	"sync"
	"testing"

	"github.com/bwmarrin/snowflake"
)

func TestDefaultIDs(t *testing.T) {
	previous := Snowflake
	t.Cleanup(func() { Snowflake = previous })
	if err := NewSnowflake(42); err != nil {
		t.Fatal(err)
	}
	const workers, perWorker = 8, 1000
	ids := make(chan int64, workers*perWorker)
	var wg sync.WaitGroup
	for range workers {
		wg.Go(func() {
			for i := range perWorker {
				if i%2 == 0 {
					ids <- NewSnowflakeID()
					continue
				}
				id, err := strconv.ParseInt(NewStrSnowflakeID(), 10, 64)
				if err != nil {
					t.Errorf("invalid string ID: %v", err)
					return
				}
				ids <- id
			}
		})
	}
	wg.Wait()
	close(ids)
	seen := make(map[int64]bool, workers*perWorker)
	for id := range ids {
		if seen[id] {
			t.Fatalf("duplicate ID %d", id)
		}
		if snowflake.ID(id).Node() != 42 {
			t.Fatalf("unexpected node in ID %d", id)
		}
		seen[id] = true
	}
	if len(seen) != workers*perWorker {
		t.Fatalf("generated %d IDs, want %d", len(seen), workers*perWorker)
	}

	initialized := Snowflake
	for _, nodeID := range []int{-1, 1024} {
		if err := NewSnowflake(nodeID); err == nil {
			t.Fatalf("accepted invalid node %d", nodeID)
		}
		if Snowflake != initialized {
			t.Fatal("failed initialization replaced the default node")
		}
	}
}
