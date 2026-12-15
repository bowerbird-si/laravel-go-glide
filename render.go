package glide

import (
	"context"
	"sync"
)

// RenderCoordinator coalesces concurrent cold renders for the same namespaced
// cache key (singleflight) and caps total simultaneous image transforms.
type RenderCoordinator struct {
	sem      chan struct{}
	mu       sync.Mutex
	inFlight map[string]*renderCall
}

type renderCall struct {
	done chan struct{}
	val  string
	err  error
}

// NewRenderCoordinator creates a coordinator allowing at most maxConcurrent
// simultaneous image renders. Non-positive values use DefaultMaxConcurrentRenders().
func NewRenderCoordinator(maxConcurrent int) *RenderCoordinator {
	if maxConcurrent <= 0 {
		maxConcurrent = DefaultMaxConcurrentRenders()
	}
	return &RenderCoordinator{
		sem:      make(chan struct{}, maxConcurrent),
		inFlight: make(map[string]*renderCall),
	}
}

// Do executes fn for key once across concurrent callers while enforcing the
// concurrency semaphore. Waiting callers return early if ctx is canceled.
func (c *RenderCoordinator) Do(ctx context.Context, key string, fn func() (string, error)) (string, error) {
	c.mu.Lock()
	if call, ok := c.inFlight[key]; ok {
		c.mu.Unlock()
		select {
		case <-call.done:
			return call.val, call.err
		case <-ctx.Done():
			return "", ctx.Err()
		}
	}
	call := &renderCall{done: make(chan struct{})}
	c.inFlight[key] = call
	c.mu.Unlock()

	defer func() {
		c.mu.Lock()
		delete(c.inFlight, key)
		c.mu.Unlock()
		close(call.done)
	}()

	// Acquire a render slot while respecting caller cancellation.
	select {
	case c.sem <- struct{}{}:
		defer func() { <-c.sem }()
	case <-ctx.Done():
		call.err = ctx.Err()
		return "", call.err
	}

	call.val, call.err = fn()
	return call.val, call.err
}
