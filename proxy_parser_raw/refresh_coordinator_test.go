package main

import (
	"context"
	"sync/atomic"
	"testing"
	"time"
)

func TestRefreshCoordinatorCancelsPrevious(t *testing.T) {
	var c refreshCoordinator
	var firstDone atomic.Bool
	r1 := c.run(context.Background(), func(ctx context.Context) {
		<-ctx.Done()
		firstDone.Store(true)
	})
	time.Sleep(20 * time.Millisecond)
	r2 := c.run(context.Background(), func(ctx context.Context) {
		time.Sleep(50 * time.Millisecond)
	})
	r1.wait()
	if !firstDone.Load() {
		t.Fatal("first run should have been cancelled")
	}
	if !r1.wasCancelled() {
		t.Fatal("first run should report cancelled")
	}
	r2.wait()
	if r2.wasCancelled() {
		t.Fatal("second run should complete")
	}
}
