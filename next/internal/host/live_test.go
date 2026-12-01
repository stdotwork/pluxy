//go:build unix

package host

import (
	"context"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stdotwork/pluxy/next/llm"
	"github.com/stdotwork/pluxy/next/protocol"
)

const (
	liveFirst  = "sk-live-first-0123456"
	liveSecond = "sk-live-second-6543210"
	liveThird  = "sk-live-third-9876543"
)

func sendMidCall(t *testing.T, g *Managed, dir, secret string) {
	t.Helper()
	g.Configure(Settings{Values: json.RawMessage(`{"token":"` + secret + `"}`), Secrets: []string{secret}})
	waitLines(t, filepath.Join(dir, "settings.log"), 2)
}

func TestSecretSentWhileAGenerateCallRunsIsRemovedFromItsReplies(t *testing.T) {
	g, dir := prepareAttach(t, "attach", attachOpts{settings: `{"token":"` + attachSecret + `"}`, secrets: []string{attachSecret}})
	t.Run("events", func(t *testing.T) {
		s := g.Generate(context.Background(), protocol.Account{ID: "a"}, llm.Request{Model: "late:" + liveSecond})
		defer s.Close()
		sendMidCall(t, g, dir, liveSecond)
		var start llm.Event
		for ev := s.Next(); ; ev = s.Next() {
			if b, _ := json.Marshal(ev); strings.Contains(string(b), liveSecond) {
				t.Errorf("the client got the secret sent during the call: %s", b)
			}
			if ev.Type == llm.EventResponseStart {
				start = ev
			}
			if ev.Terminal() {
				if ev.Type != llm.EventFinish {
					t.Errorf("the call ended with %+v; want a finish", ev)
				}
				break
			}
		}
		if start.Response == nil || start.Response.ID != "id-"+protocol.Redacted {
			t.Errorf("response.start %+v; want the id with the secret redacted", start.Response)
		}
	})
	t.Run("error", func(t *testing.T) {
		s := g.Generate(context.Background(), protocol.Account{ID: "a"}, llm.Request{Model: "late-error:" + liveThird})
		defer s.Close()
		sendMidCall(t, g, dir, liveThird)
		var last llm.Event
		for last = s.Next(); !last.Terminal(); last = s.Next() {
		}
		if last.Type != llm.EventError || strings.Contains(last.Error.Message, liveThird) || !strings.Contains(last.Error.Message, protocol.Redacted) {
			t.Errorf("the call ended with %+v; want its error with the secret sent during the call redacted", last)
		}
	})
}

func TestSecretSentWhileAnEndpointCallRunsIsRemovedFromItsBody(t *testing.T) {
	g, dir := prepareAttach(t, "attach", attachOpts{settings: `{"token":"` + attachSecret + `"}`, secrets: []string{attachSecret}})
	s := g.Endpoint(context.Background(), protocol.Account{ID: "a"}, splitRequest("late:"+liveSecond))
	defer s.Close()
	sendMidCall(t, g, dir, liveSecond)
	if ev := s.Next(); ev.Type != llm.EventResponseStart {
		t.Fatalf("first event = %+v; want response.start", ev)
	}
	body, last := readBody(t, s)
	if strings.Contains(body, liveSecond) {
		t.Errorf("the client got the secret sent during the call: %q", body)
	}
	if want := "token " + protocol.Redacted + " end"; body != want || last.Type != llm.EventFinish {
		t.Errorf("body %q ending with %s; want %q ending with a finish", body, last.Type, want)
	}
}

func TestLoginRepliesLoseASecretSentWhileItRuns(t *testing.T) {
	ext := &Extension{manifest: &Manifest{ID: "test/x"}}
	ext.holdPackageSettings(Settings{Secrets: []string{liveFirst}})
	l := &LoginCall{ext: ext, ctx: context.Background(), secretInputs: map[string]bool{}}
	l.addSecrets(map[string]string{"code": "typed-code-12345"})
	text := "a " + liveFirst + " b " + liveSecond
	if got, want := l.redactor().String(text), "a "+protocol.Redacted+" b "+liveSecond; got != want {
		t.Fatalf("before the change: %q; want %q", got, want)
	}
	ext.holdPackageSettings(Settings{Secrets: []string{liveSecond}})
	if got, want := l.redactor().String(text), "a "+protocol.Redacted+" b "+protocol.Redacted; got != want {
		t.Errorf("after the change: %q; want %q", got, want)
	}
	ev := l.redactor().Event(llm.Event{Type: llm.EventError, Error: &llm.Error{Message: "bad " + liveSecond}})
	if ev.Error.Message != "bad "+protocol.Redacted {
		t.Errorf("error %q; want the secret redacted", ev.Error.Message)
	}
}

func TestLiveRedactorCleansDiagnosticsAfterTheChange(t *testing.T) {
	ext := &Extension{}
	ext.holdPackageSettings(Settings{Secrets: []string{liveFirst}})
	l := ext.accountRedactor(protocol.Account{ID: "a"}, nil)
	d := protocol.Diagnostic{Upstream: []protocol.UpstreamExchange{{Error: "failed with " + liveSecond}}}
	if got := l.diagnostic(d).Upstream[0].Error; got != "failed with "+liveSecond {
		t.Fatalf("before the change: %q; want it untouched", got)
	}
	ext.holdPackageSettings(Settings{Secrets: []string{liveSecond}})
	if got := l.diagnostic(d).Upstream[0].Error; got != "failed with "+protocol.Redacted {
		t.Errorf("after the change: %q; want the secret redacted", got)
	}
}

func TestLiveBodyAddsAStageForEachChange(t *testing.T) {
	ext := &Extension{}
	ext.holdPackageSettings(Settings{Secrets: []string{liveFirst}})
	b := ext.accountRedactor(protocol.Account{ID: "a"}, nil).Body()
	var out strings.Builder
	out.WriteString(b.Write("a " + liveFirst[:6]))
	ext.holdPackageSettings(Settings{Secrets: []string{liveSecond}})
	out.WriteString(b.Write(liveFirst[6:] + " b " + liveSecond + " "))
	ext.holdPackageSettings(Settings{Secrets: []string{liveThird}})
	out.WriteString(b.Write(liveThird[:5]))
	out.WriteString(b.Write(liveThird[5:] + " z"))
	out.WriteString(b.Flush())
	if want := "a [redacted] b [redacted] [redacted] z"; out.String() != want {
		t.Errorf("body %q; want %q", out.String(), want)
	}
	if len(b.stages) != 3 {
		t.Errorf("%d stages; want one for the start and one for each change", len(b.stages))
	}
}

func TestLiveRedactorCostsNothingExtraWhileNothingChanges(t *testing.T) {
	ext := &Extension{}
	ext.holdPackageSettings(Settings{Secrets: []string{liveFirst}})
	l := ext.accountRedactor(protocol.Account{ID: "a"}, nil)
	ev := llm.Event{Type: llm.EventResponseStart, Response: &llm.ResponseInfo{ID: "r", Model: "m"}}
	if n := testing.AllocsPerRun(100, func() { _ = l.later() }); n != 0 {
		t.Errorf("later allocated %v times with no change; want 0", n)
	}
	plain := testing.AllocsPerRun(100, func() { _ = l.base.Event(ev); _ = l.base.String("some text") })
	live := testing.AllocsPerRun(100, func() { _ = l.Event(ev); _ = l.String("some text") })
	if live != plain {
		t.Errorf("the live redactor allocated %v times per event and string; the plain one %v", live, plain)
	}
	ext.holdPackageSettings(Settings{Secrets: []string{liveSecond}})
	first := l.later()
	if first == nil || l.later() != first {
		t.Errorf("after the change the redactor was not built once and reused")
	}
}
