package wsrelay

import (
	"sync"
	"testing"
)

func TestPendingRequestDeliverAndCloseAreRaceFree(t *testing.T) {
	req := &pendingRequest{ch: make(chan Message, 1), done: make(chan struct{})}
	var wg sync.WaitGroup
	for range 64 {
		wg.Add(2)
		go func() {
			defer wg.Done()
			req.deliver(Message{Type: MessageTypeStreamChunk})
		}()
		go func() {
			defer wg.Done()
			req.close()
		}()
	}
	wg.Wait()

	if req.deliver(Message{Type: MessageTypeStreamChunk}) {
		t.Fatal("deliver() = true after close, want false")
	}
}
