package main

import (
	"context"
	"errors"
	"log"
	"sync"
)

// refreshCoordinator: новый refresh отменяет предыдущий (без очереди sync POST / ticker).
type refreshCoordinator struct {
	mu     sync.Mutex
	cancel context.CancelFunc
	gen    uint64
}

type refreshRun struct {
	done      chan struct{}
	cancelled bool
}

func (c *refreshCoordinator) run(parent context.Context, fn func(context.Context)) *refreshRun {
	c.mu.Lock()
	if c.cancel != nil {
		c.cancel()
	}
	c.gen++
	myGen := c.gen
	ctx, cancel := context.WithCancel(parent)
	c.cancel = cancel
	c.mu.Unlock()

	r := &refreshRun{done: make(chan struct{})}
	go func() {
		defer close(r.done)
		fn(ctx)
		if errors.Is(ctx.Err(), context.Canceled) {
			r.cancelled = true
			log.Printf("mir-tunnel refresh: отменён (новый /refresh или ticker)")
		}
		c.mu.Lock()
		if c.gen == myGen {
			c.cancel = nil
		}
		c.mu.Unlock()
	}()
	return r
}

func (r *refreshRun) wait() {
	<-r.done
}

func (r *refreshRun) wasCancelled() bool {
	return r.cancelled
}

func (c *refreshCoordinator) isRunning() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.cancel != nil
}

