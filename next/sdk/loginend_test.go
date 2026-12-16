package sdk

import (
	"testing"

	"github.com/stdotwork/pluxy/next/protocol"
)

func TestALoginEndSentBeforeCoreClosedReachesTheHooks(t *testing.T) {
	for range 200 {
		s := &LoginSession{ended: make(chan protocol.LoginEnd, 1), closed: make(chan struct{})}
		s.ended <- protocol.LoginEnd{State: "failed", Code: "same_account"}
		close(s.closed)
		var got *protocol.LoginEnd
		s.OnEnd(func(end *protocol.LoginEnd) { got = end })
		s.finish()
		if got == nil || got.Code != "same_account" {
			t.Fatalf("the hook got %+v, want the end core sent before it closed the login", got)
		}
	}
}
