package host

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/stdotwork/pluxy/next/llm"
	"github.com/stdotwork/pluxy/next/protocol"
)

func TestAnAccountCheckQueuedOnAReplacedProviderIsRefusedAndStartsNothing(t *testing.T) {
	g, _ := prepareFake(t, "serve", 20*time.Millisecond)
	waitState(t, g, StateIdle)
	g.info.ProtocolMinor = max(g.info.ProtocolMinor, 4)
	g.info.Operations = append(g.info.Operations, protocol.OpCheck)
	if !ChecksAccounts(g.Info()) {
		t.Fatal("the extension is not set up to check accounts")
	}
	starting := make(chan struct{})
	g.mu.Lock()
	g.starting = starting
	g.mu.Unlock()

	type answer struct {
		result *protocol.CheckResult
		err    *llm.Error
	}
	answered := make(chan answer, 1)
	go func() {
		r, e := g.Check(context.Background(), protocol.Account{ID: "a"})
		answered <- answer{r, e}
	}()
	time.Sleep(50 * time.Millisecond)
	stopped := make(chan struct{})
	go func() {
		g.Stop()
		close(stopped)
	}()
	time.Sleep(50 * time.Millisecond)
	close(starting)

	select {
	case a := <-answered:
		if a.result != nil || a.err == nil || a.err.Code != llm.CodeExtensionUnavailable || !strings.Contains(a.err.Message, "this generation has stopped") {
			t.Fatalf("the queued check = %+v, %+v; want extension_unavailable saying this generation has stopped", a.result, a.err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("the queued check never answered")
	}
	<-stopped
	if hasProgram(g) {
		t.Fatalf("the replaced provider runs program %d after the queued check", g.Status().PID)
	}
	if r, e := g.Check(context.Background(), protocol.Account{ID: "b"}); r != nil || e == nil || !strings.Contains(e.Message, "this generation has stopped") {
		t.Fatalf("a check after the replacement = %+v, %+v; want the same refusal", r, e)
	}
	if hasProgram(g) {
		t.Fatal("a check after the replacement started the program")
	}
}
