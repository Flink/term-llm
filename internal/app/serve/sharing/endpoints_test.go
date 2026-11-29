package sharing

import (
	"context"
	"sync"
	"sync/atomic"
	"testing"
)

func TestShareInvocationConcurrencyIsBounded(t *testing.T) {
	server := &Endpoints{}
	var active atomic.Int32
	var maximum atomic.Int32
	start := make(chan struct{})
	entered := make(chan struct{}, 8)
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if err := server.withInvocation(context.Background(), func() error {
				current := active.Add(1)
				for {
					old := maximum.Load()
					if current <= old || maximum.CompareAndSwap(old, current) {
						break
					}
				}
				entered <- struct{}{}
				<-start
				active.Add(-1)
				return nil
			}); err != nil {
				t.Errorf("withShareInvocation: %v", err)
			}
		}()
	}
	<-entered
	close(start)
	wg.Wait()
	if maximum.Load() != 1 {
		t.Fatalf("maximum concurrent invocations=%d, want 1", maximum.Load())
	}
}
