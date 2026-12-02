package hooks

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/stdotwork/pluxy/next/llm"
)

func TestCheckAcceptsEveryAllowedPhaseAndMode(t *testing.T) {
	decls := []Decl{
		{ID: "a", Phase: "request", Mode: "observe"},
		{ID: "b", Phase: "request", Mode: "observe", Fields: Fields},
		{ID: "c", Phase: "request", Mode: "gate", OnError: "pass", Fields: []string{"system", "messages.last"}},
		{ID: "d", Phase: "request", Mode: "gate", OnError: "refuse", BudgetMS: ptr(1)},
		{ID: "e", Phase: "request", Mode: "transform", Formats: []string{llm.FormatAnthropicMessages}, BudgetMS: ptr(MaxBudgetMS)},
		{ID: "f", Phase: "request", Mode: "transform", Formats: Formats},
		{ID: "g", Phase: "attempt", Mode: "observe", Fields: []string{"tools"}},
		{ID: "h", Phase: "attempt", Mode: "gate", OnError: "refuse"},
		{ID: "i", Phase: "attempt", Mode: "transform"},
		{ID: "j", Phase: "reply", Mode: "observe"},
		{ID: "0", Phase: "reply", Mode: "observe"},
		{ID: "a_b-c9", Phase: "reply", Mode: "observe"},
		{ID: strings.Repeat("z", 64), Phase: "reply", Mode: "observe"},
		{ID: "k", Phase: "request", Mode: "gate", OnError: "pass", Formats: []string{llm.FormatAnthropicMessages}, Fields: []string{FieldNative}},
		{ID: "l", Phase: "request", Mode: "observe", Formats: Formats},
		{ID: "m", Phase: "attempt", Mode: "transform", Formats: []string{llm.FormatOpenAIChat}},
		{ID: "n", Phase: "attempt", Mode: "gate", OnError: "refuse", Formats: []string{llm.FormatOpenAIChat}},
		{ID: "o", Phase: "attempt", Mode: "observe", Formats: []string{llm.FormatOpenAIChat}, Fields: []string{FieldNative}},
		{ID: "p", Phase: "reply", Mode: "observe", Formats: []string{llm.FormatAnthropicMessages, llm.FormatOpenAIResponses}},
	}
	if err := Check(decls); err != nil {
		t.Fatal(err)
	}
	if err := Check(nil); err != nil {
		t.Fatalf("no hooks: %v", err)
	}
}

func TestCheckRefusesWhatTheManifestMustNotSay(t *testing.T) {
	fmtOK := []string{llm.FormatOpenAIChat}
	cases := []struct {
		name string
		decl Decl
		want string
	}{
		{"empty id", Decl{Phase: "reply", Mode: "observe"}, "id must be 1 to 64 characters"},
		{"id of 65 characters", Decl{ID: strings.Repeat("a", 65), Phase: "reply", Mode: "observe"}, "id must be 1 to 64 characters"},
		{"upper-case id", Decl{ID: "Gate", Phase: "reply", Mode: "observe"}, "id must be 1 to 64 characters"},
		{"id starting with a dash", Decl{ID: "-gate", Phase: "reply", Mode: "observe"}, "id must be 1 to 64 characters"},
		{"id starting with an underscore", Decl{ID: "_gate", Phase: "reply", Mode: "observe"}, "id must be 1 to 64 characters"},
		{"id with a dot", Decl{ID: "a.b", Phase: "reply", Mode: "observe"}, "id must be 1 to 64 characters"},
		{"id with a slash", Decl{ID: "a/b", Phase: "reply", Mode: "observe"}, "id must be 1 to 64 characters"},
		{"unknown phase", Decl{ID: "x", Phase: "response", Mode: "observe"}, "phase must be request, attempt or reply"},
		{"no phase", Decl{ID: "x", Mode: "observe"}, "phase must be request, attempt or reply"},
		{"reply gate", Decl{ID: "x", Phase: "reply", Mode: "gate", OnError: "pass"}, "a reply hook's mode must be observe"},
		{"reply transform", Decl{ID: "x", Phase: "reply", Mode: "transform"}, "a reply hook's mode must be observe"},
		{"unknown mode", Decl{ID: "x", Phase: "request", Mode: "tap"}, "a request hook's mode must be"},
		{"no mode", Decl{ID: "x", Phase: "attempt"}, "hook's mode must be"},
		{"gate without on_error", Decl{ID: "x", Phase: "request", Mode: "gate"}, "a gate must say with on_error"},
		{"attempt gate without on_error", Decl{ID: "x", Phase: "attempt", Mode: "gate"}, "a gate must say with on_error"},
		{"observe with on_error pass", Decl{ID: "x", Phase: "request", Mode: "observe", OnError: "pass"}, "an observe hook is never waited on, so it takes no on_error"},
		{"observe with on_error refuse", Decl{ID: "x", Phase: "attempt", Mode: "observe", OnError: "refuse"}, "takes no on_error"},
		{"reply observe with on_error", Decl{ID: "x", Phase: "reply", Mode: "observe", OnError: "pass"}, "takes no on_error"},
		{"unknown on_error", Decl{ID: "x", Phase: "request", Mode: "gate", OnError: "ignore"}, "on_error must be pass or refuse"},
		{"budget 0", Decl{ID: "x", Phase: "request", Mode: "gate", OnError: "pass", BudgetMS: ptr(0)}, "budget_ms must be 1 to 2000"},
		{"negative budget", Decl{ID: "x", Phase: "request", Mode: "gate", OnError: "pass", BudgetMS: ptr(-5)}, "budget_ms must be 1 to 2000"},
		{"budget past the maximum", Decl{ID: "x", Phase: "request", Mode: "gate", OnError: "pass", BudgetMS: ptr(MaxBudgetMS + 1)}, "budget_ms must be 1 to 2000"},
		{"request transform without formats", Decl{ID: "x", Phase: "request", Mode: "transform"}, "must list the client formats it reads in formats"},
		{"request transform with fields", Decl{ID: "x", Phase: "request", Mode: "transform", Formats: fmtOK, Fields: []string{"system"}}, "fields are for observe and gate hooks"},
		{"request transform with an unknown format", Decl{ID: "x", Phase: "request", Mode: "transform", Formats: []string{"openai.chat", "grpc"}}, `formats[1]: "grpc" is not a client format`},
		{"request gate with an unknown format", Decl{ID: "x", Phase: "request", Mode: "gate", OnError: "pass", Formats: []string{"grpc"}}, `formats[0]: "grpc" is not a client format`},
		{"reply hook with an unknown format", Decl{ID: "x", Phase: "reply", Mode: "observe", Formats: []string{"openai.chat", "openai"}}, `formats[1]: "openai" is not a client format`},
		{"fields on a reply hook", Decl{ID: "x", Phase: "reply", Mode: "observe", Fields: []string{"system"}}, "a reply hook gets the reply's events"},
		{"unknown field", Decl{ID: "x", Phase: "request", Mode: "observe", Fields: []string{"system", "headers"}}, `fields[1]: "headers" is not a field`},
		{"repeated field", Decl{ID: "x", Phase: "attempt", Mode: "gate", OnError: "pass", Fields: []string{"tools", "system", "tools"}}, `fields: "tools" is listed twice`},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			err := Check([]Decl{c.decl})
			if err == nil {
				t.Fatalf("Check accepted %+v", c.decl)
			}
			if !strings.Contains(err.Error(), c.want) {
				t.Errorf("Check said %q, want it to say %q", err, c.want)
			}
			if !strings.HasPrefix(err.Error(), "contributes.hooks[0]") {
				t.Errorf("Check said %q, want it to name contributes.hooks[0]", err)
			}
			if _, err := New("acme/x", "X", []Decl{c.decl}, &fakeCaller{}); err == nil {
				t.Errorf("New accepted %+v", c.decl)
			}
		})
	}
}

func TestCheckNamesTheHookItRefuses(t *testing.T) {
	err := Check([]Decl{
		{ID: "fine", Phase: "reply", Mode: "observe"},
		{ID: "broken", Phase: "request", Mode: "gate"},
	})
	if err == nil || !strings.Contains(err.Error(), "contributes.hooks[1] (broken)") {
		t.Fatalf("Check said %v, want it to name contributes.hooks[1] (broken)", err)
	}
}

func TestCheckRefusesTheSameIDTwice(t *testing.T) {
	err := Check([]Decl{
		{ID: "same", Phase: "request", Mode: "observe"},
		{ID: "other", Phase: "reply", Mode: "observe"},
		{ID: "same", Phase: "reply", Mode: "observe"},
	})
	if err == nil || !strings.Contains(err.Error(), `contributes.hooks[2]: the id "same" is used twice`) {
		t.Fatalf("Check said %v", err)
	}
}

func TestCheckRefusesMoreThanMaxHooks(t *testing.T) {
	list := func(n int) []Decl {
		var out []Decl
		for i := range n {
			out = append(out, Decl{ID: fmt.Sprintf("h%d", i), Phase: "reply", Mode: "observe"})
		}
		return out
	}
	if err := Check(list(MaxHooks)); err != nil {
		t.Fatalf("%d hooks: %v", MaxHooks, err)
	}
	err := Check(list(MaxHooks + 1))
	if err == nil || !strings.Contains(err.Error(), "more than 32 hooks") {
		t.Fatalf("%d hooks: %v", MaxHooks+1, err)
	}
}

func TestDeclRefusesAKeyItDoesNotKnow(t *testing.T) {
	var d Decl
	err := json.Unmarshal([]byte(`{"id":"x","phase":"reply","mode":"observe","timeout_ms":5}`), &d)
	if err == nil || !strings.Contains(err.Error(), "timeout_ms") {
		t.Fatalf("a hook with an unknown key: %v", err)
	}
	if err := json.Unmarshal([]byte(`{"id":"x","phase":"request","mode":"gate","on_error":"pass","budget_ms":50,"fields":["system"]}`), &d); err != nil {
		t.Fatal(err)
	}
	if d.BudgetMS == nil || *d.BudgetMS != 50 || d.OnError != "pass" || len(d.Fields) != 1 {
		t.Errorf("decoded %+v", d)
	}
}

func TestStepsFollowWhatThePackageDeclares(t *testing.T) {
	cases := []struct {
		name                         string
		decls                        []Decl
		body, request, attempt, repl int
	}{
		{"request transform", []Decl{requestTransform("openai.chat")}, 1, 0, 0, 0},
		{"request gate", []Decl{requestGate("pass")}, 0, 1, 0, 0},
		{"request observe", []Decl{requestObserve()}, 0, 1, 0, 0},
		{"attempt gate, transform and observe", []Decl{attemptGate("pass"), attemptTransform(), {ID: "o", Phase: "attempt", Mode: "observe"}}, 0, 0, 1, 0},
		{"reply tap", []Decl{replyTap()}, 0, 0, 0, 1},
		{"all", []Decl{requestTransform("openai.chat"), requestGate("pass"), attemptGate("pass"), replyTap()}, 1, 1, 1, 1},
	}
	for _, c := range cases {
		p, _ := newPackage(t, &fakeCaller{}, c.decls...)
		st := p.Steps()
		if len(st.Body) != c.body || len(st.Request) != c.request || len(st.Attempt) != c.attempt || len(st.Reply) != c.repl {
			t.Errorf("%s: steps body %d request %d attempt %d reply %d, want %d %d %d %d", c.name, len(st.Body), len(st.Request), len(st.Attempt), len(st.Reply), c.body, c.request, c.attempt, c.repl)
		}
	}
}

func TestReadsRequestsFollowsFieldsReplyAndTransform(t *testing.T) {
	cases := []struct {
		name  string
		decls []Decl
		want  bool
	}{
		{"gate without fields", []Decl{requestGate("pass")}, false},
		{"attempt transform", []Decl{attemptTransform()}, false},
		{"gate with fields", []Decl{{ID: "x", Phase: "request", Mode: "gate", OnError: "pass", Fields: []string{"system"}}}, true},
		{"reply tap", []Decl{replyTap()}, true},
		{"request transform", []Decl{requestTransform("openai.chat")}, true},
	}
	for _, c := range cases {
		if got := ReadsRequests(c.decls); got != c.want {
			t.Errorf("%s: ReadsRequests = %v, want %v", c.name, got, c.want)
		}
	}
}

func TestNeedsNativeMinorFollowsTheFieldNativeAndFormatsOutsideATransform(t *testing.T) {
	cases := []struct {
		name  string
		decls []Decl
		want  bool
	}{
		{"none", nil, false},
		{"fields of 0.41", []Decl{requestObserve(FieldSystem, FieldRequest)}, false},
		{"request transform with formats", []Decl{requestTransform(llm.FormatOpenAIChat)}, false},
		{"field native", []Decl{requestObserve(FieldNative)}, true},
		{"formats on a gate", []Decl{{ID: "x", Phase: "request", Mode: "gate", OnError: "pass", Formats: []string{llm.FormatOpenAIChat}}}, true},
		{"formats on an attempt hook", []Decl{requestTransform(llm.FormatOpenAIChat), {ID: "y", Phase: "attempt", Mode: "observe", Formats: []string{llm.FormatOpenAIChat}}}, true},
		{"formats on a reply hook", []Decl{{ID: "x", Phase: "reply", Mode: "observe", Formats: []string{llm.FormatOpenAIChat}}}, true},
	}
	for _, c := range cases {
		if got := NeedsNativeMinor(c.decls); got != c.want {
			t.Errorf("%s: NeedsNativeMinor = %v, want %v", c.name, got, c.want)
		}
	}
}

func TestEveryClientEndpointFormatCanBeNamedByARequestTransform(t *testing.T) {
	for _, f := range []string{llm.FormatOpenAIAudioTranscriptions, llm.FormatOpenAIAudioTranslations, llm.FormatOpenAIImagesEdits, llm.FormatOpenAIAudioSpeech} {
		if err := Check([]Decl{{ID: "x", Phase: "request", Mode: "transform", Formats: []string{f}}}); err != nil {
			t.Errorf("format %s: %v", f, err)
		}
	}
}
