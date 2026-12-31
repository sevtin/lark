package xstat

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestRunCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := Run(ctx, time.Hour); !errors.Is(err, context.Canceled) {
		t.Fatalf("error = %v", err)
	}
	if err := Run(context.Background(), 0); err == nil {
		t.Fatal("accepted zero interval")
	}
}
