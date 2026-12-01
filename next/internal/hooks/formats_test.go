package hooks

import (
	"context"
	"slices"
	"strings"
	"testing"

	"github.com/stdotwork/pluxy/next/internal/contrib"
	"github.com/stdotwork/pluxy/next/llm"
	"github.com/stdotwork/pluxy/next/protocol"
)

func requestIn(format string) context.Context {
	return contrib.WithInfo(context.Background(), &contrib.Info{ID: "r-" + format, Entry: contrib.EntryGenerate, Format: format})
}

func TestHooksThatListFormatsAreCalledOnlyForRequestsInThem(t *testing.T) {
	runs := map[string]func(t *testing.T, p *Package, format string){
		"request": func(t *testing.T, p *Package, format string) {
			if e := p.Steps().Request[0].Request(requestIn(format), &contrib.Request{Entry: contrib.EntryGenerate, Format: format, LLM: simpleRequest()}); e != nil {
				t.Fatal(e)
			}
		},
		"attempt": func(t *testing.T, p *Package, format string) {
			if e := runAttempt(t, requestIn(format), p, &contrib.Attempt{Account: "a", Public: "a", LLM: simpleRequest()}); e != nil {
				t.Fatal(e)
			}
		},
		"reply": func(t *testing.T, p *Package, format string) {
			startTap(t, requestIn(format), p)(finishEvent)
		},
	}
	decls := []Decl{
		{ID: "gate", Phase: protocol.HookPhaseRequest, Mode: protocol.HookGate, OnError: OnErrorPass},
		{ID: "watch", Phase: protocol.HookPhaseRequest, Mode: protocol.HookObserve},
		{ID: "pick", Phase: protocol.HookPhaseAttempt, Mode: protocol.HookGate, OnError: OnErrorRefuse},
		{ID: "head", Phase: protocol.HookPhaseAttempt, Mode: protocol.HookTransform},
		{ID: "look", Phase: protocol.HookPhaseAttempt, Mode: protocol.HookObserve},
		{ID: "tap", Phase: protocol.HookPhaseReply, Mode: protocol.HookObserve},
	}
	for _, d := range decls {
		t.Run(d.ID, func(t *testing.T) {
			d.Formats = []string{llm.FormatAnthropicMessages, llm.FormatGeminiGenerate}
			fc := &fakeCaller{}
			p, _ := newPackage(t, fc, d)
			run := runs[d.Phase]
			for _, format := range []string{llm.FormatOpenAIChat, llm.FormatOpenAIResponses, llm.FormatAnthropicMessages, "", llm.FormatGeminiGenerate} {
				run(t, p, format)
			}
			eventually(t, "both calls", func() bool { return fc.count() >= 2 })
			eventually(t, "every call to end", func() bool { return len(p.async) == 0 })
			got := []string{}
			for _, c := range fc.calls() {
				got = append(got, c.call.Request.Format)
			}
			slices.Sort(got)
			if want := []string{llm.FormatAnthropicMessages, llm.FormatGeminiGenerate}; !slices.Equal(got, want) {
				t.Fatalf("the hook was called for formats %q, want once for each of %q", got, want)
			}
		})
	}
}

func TestHooksWithoutFormatsAreCalledForEveryRequest(t *testing.T) {
	fc := &fakeCaller{}
	p, _ := newPackage(t, fc, attemptGate(OnErrorPass))
	for _, format := range []string{llm.FormatOpenAIChat, llm.FormatAnthropicMessages, ""} {
		if e := runAttempt(t, requestIn(format), p, &contrib.Attempt{Account: "a", Public: "a", LLM: simpleRequest()}); e != nil {
			t.Fatal(e)
		}
	}
	if fc.count() != 3 {
		t.Fatalf("%d calls, want one for each of 3 requests", fc.count())
	}
}

func TestAPackagesOwnGenerateRunsNoneOfItsHooksAndOnlyOthersHooksWithoutFormats(t *testing.T) {
	decls := []Decl{
		requestGate(OnErrorRefuse),
		requestObserve(FieldParams),
		attemptGate(OnErrorRefuse),
		attemptTransform(),
		{ID: "look", Phase: protocol.HookPhaseAttempt, Mode: protocol.HookObserve},
		replyTap(),
	}
	for _, d := range decls {
		for _, formats := range [][]string{nil, {llm.FormatOpenAIChat}} {
			for _, maker := range []string{"acme/guard", "acme/other", ""} {
				d.Formats = formats
				t.Run(d.ID+"/"+strings.Join(formats, ",")+"/"+maker, func(t *testing.T) {
					fc := &fakeCaller{}
					fc.answer(protocol.HookResult{Action: protocol.HookContinue}, nil)
					p, _ := newPackage(t, fc, d)
					steps := p.Steps()
					ctx := context.Background()
					if maker != "" {
						ctx = MadeBy(ctx, maker)
					}
					for _, s := range steps.Request {
						_ = s.Request(ctx, &contrib.Request{Entry: contrib.EntryGenerate, Format: llm.FormatOpenAIChat, LLM: simpleRequest()})
					}
					for _, s := range steps.Attempt {
						_ = s.Attempt(ctx, &contrib.Attempt{Account: "a", Public: "a", LLM: simpleRequest()})
					}
					for _, s := range steps.Reply {
						s.Reply(ctx, &contrib.Reply{Entry: contrib.EntryGenerate, Model: "m"})(finishEvent)
					}
					if len(steps.Request)+len(steps.Attempt)+len(steps.Reply) != 1 {
						t.Fatalf("the package has %d request, %d attempt and %d reply steps, want one step", len(steps.Request), len(steps.Attempt), len(steps.Reply))
					}
					want := 1
					if maker == p.ID || len(formats) > 0 {
						want = 0
					}
					eventually(t, "every call to end", func() bool { return len(p.async) == 0 && fc.count() >= want })
					if got := fc.count(); got != want {
						t.Fatalf("the hook was called %d times for a request with no client request info made by %q, want %d", got, maker, want)
					}
				})
			}
		}
	}
}
