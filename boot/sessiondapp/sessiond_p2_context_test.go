package sessiondapp

import (
	"context"
	"testing"
	"time"
)

func TestHostInvokeTurnContextOutlivesRPC(t *testing.T) {
	parent, cancel := context.WithCancel(context.Background())
	turnContext := hostInvokeTurnContext(parent)
	cancel()

	select {
	case <-turnContext.Done():
		t.Fatalf("host.invoke did not detach the accepted turn from RPC cancellation: %v", turnContext.Err())
	case <-time.After(25 * time.Millisecond):
	}
}
