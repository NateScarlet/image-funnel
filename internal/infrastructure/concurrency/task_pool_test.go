package concurrency

import (
	"errors"
	"sync/atomic"
	"testing"
	"time"
)

func TestFixedTaskPoolLimitsConcurrencyAndDrainsOnClose(t *testing.T) {
	const (
		workers = 2
		tasks   = 8
	)
	pool := NewFixedTaskPool(workers)
	started := make(chan struct{}, tasks)
	release := make(chan struct{})
	var active, peak, completed atomic.Int32
	for i := 0; i < tasks; i++ {
		if err := pool.Submit(func() {
			current := active.Add(1)
			for {
				old := peak.Load()
				if current <= old || peak.CompareAndSwap(old, current) {
					break
				}
			}
			started <- struct{}{}
			<-release
			active.Add(-1)
			completed.Add(1)
		}); err != nil {
			t.Fatalf("submit task %d: %v", i, err)
		}
	}

	for i := 0; i < workers; i++ {
		select {
		case <-started:
		case <-time.After(time.Second):
			t.Fatalf("only %d workers started", i)
		}
	}
	select {
	case <-started:
		t.Fatal("more tasks started than worker limit")
	case <-time.After(20 * time.Millisecond):
	}
	close(release)
	pool.Close()
	if got := completed.Load(); got != tasks {
		t.Fatalf("completed = %d, want %d", got, tasks)
	}
	if got := peak.Load(); got > workers {
		t.Fatalf("peak concurrency = %d, want <= %d", got, workers)
	}
}

func TestFixedTaskPoolSubmitDoesNotBlockOnFullRunningSet(t *testing.T) {
	pool := NewFixedTaskPool(1)
	block := make(chan struct{})
	started := make(chan struct{})
	if err := pool.Submit(func() { close(started); <-block }); err != nil {
		t.Fatalf("submit blocking task: %v", err)
	}
	<-started
	done := make(chan struct{})
	go func() {
		for i := 0; i < 100; i++ {
			_ = pool.Submit(func() {})
		}
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("Submit blocked while workers were busy")
	}
	close(block)
	pool.Close()
}

func TestFixedTaskPoolSubmitAfterCloseReturnsError(t *testing.T) {
	pool := NewFixedTaskPool(1)
	pool.Close()
	err := pool.Submit(func() {})
	if !errors.Is(err, ErrTaskPoolClosed) {
		t.Fatalf("Submit after Close error = %v, want ErrTaskPoolClosed", err)
	}
}
