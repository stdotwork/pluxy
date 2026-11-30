package rules

import (
	"context"
	"encoding/json"
	"os"
	"reflect"
	"strings"
	"testing"

	"github.com/stdotwork/pluxy/next/internal/contrib"
)

func runAttempt(t *testing.T, s *Set, headers map[string]string) map[string]string {
	t.Helper()
	a := &contrib.Attempt{Account: "acct", Headers: headers}
	if e := s.Attempt(context.Background(), a); e != nil {
		t.Fatalf("an attempt rule refused: %+v", e)
	}
	return a.Headers
}

func TestAttemptRuleSetsHeaders(t *testing.T) {
	s := mustSet(t, attempt("tag", map[string]string{"X-Team": "blue", "x-env": "prod"}))
	got := runAttempt(t, s, map[string]string{"Other": "keep"})
	want := map[string]string{"Other": "keep", "X-Team": "blue", "X-Env": "prod"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("headers = %v, want %v", got, want)
	}
}

func TestAttemptRuleSetReplacesAHeaderOfTheSameNameInAnyCase(t *testing.T) {
	s := mustSet(t, attempt("tag", map[string]string{"X-Team": "blue"}))
	got := runAttempt(t, s, map[string]string{"x-team": "red", "X-TEAM": "green", "Other": "keep"})
	want := map[string]string{"X-Team": "blue", "Other": "keep"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("headers = %v, want %v", got, want)
	}
}

func TestAttemptRuleRemovedHeadersAreSentAsEmptyValues(t *testing.T) {
	s := mustSet(t, attempt("drop", nil, "X-Trace", "user-agent"))
	got := runAttempt(t, s, map[string]string{"x-trace": "abc", "Other": "keep"})
	want := map[string]string{"X-Trace": "", "User-Agent": "", "Other": "keep"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("headers = %v, want %v", got, want)
	}
}

func TestAttemptRuleStartsFromNoHeaders(t *testing.T) {
	s := mustSet(t, attempt("both", map[string]string{"X-Team": "blue"}, "X-Trace"))
	got := runAttempt(t, s, nil)
	if want := map[string]string{"X-Team": "blue", "X-Trace": ""}; !reflect.DeepEqual(got, want) {
		t.Fatalf("headers = %v, want %v", got, want)
	}
}

func TestAttemptRulesApplyInOrder(t *testing.T) {
	s := mustSet(t,
		attempt("set", map[string]string{"X-Team": "blue"}),
		attempt("remove", nil, "x-team"),
		attempt("again", map[string]string{"X-Other": "1"}),
	)
	got := runAttempt(t, s, map[string]string{})
	if want := map[string]string{"X-Team": "", "X-Other": "1"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("headers = %v, want %v", got, want)
	}
	st := s.Status().Rules
	if len(st) != 3 || st[0].Runs != 1 || st[1].Runs != 1 || st[2].Runs != 1 || st[0].Phase != PhaseAttempt {
		t.Fatalf("status = %+v", st)
	}
	runAttempt(t, s, map[string]string{})
	if st := s.Status().Rules; st[0].Runs != 2 {
		t.Fatalf("status = %+v", st)
	}
}

func TestSecretGuardRulesAreAcceptedAndPassTheInstallFilter(t *testing.T) {
	raw, err := os.ReadFile("../../extensions/secret-guard/pluxy-extension.json")
	if err != nil {
		t.Fatal(err)
	}
	var m struct {
		Contributes struct {
			Rules         []Decl `json:"rules"`
			RulesBudgetMS *int   `json:"rules_budget_ms"`
		} `json:"contributes"`
	}
	if err := json.Unmarshal(raw, &m); err != nil {
		t.Fatal(err)
	}
	if len(m.Contributes.Rules) == 0 {
		t.Fatal("secret-guard lists no rules")
	}
	s, err := Compile("pluxy/secret-guard", "Secret guard", m.Contributes.Rules, m.Contributes.RulesBudgetMS)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Filter(); err != nil {
		t.Fatalf("the install filter refused secret-guard: %v", err)
	}
	for _, rs := range s.Status().Rules {
		if rs.Phase != PhaseRequest || rs.OnError != OnErrorRefuse {
			t.Errorf("rule %+v: want a request rule that refuses what it cannot check", rs)
		}
	}
}

func TestSecretGuardRemovesAKeyFromARequestBody(t *testing.T) {
	raw, err := os.ReadFile("../../extensions/secret-guard/pluxy-extension.json")
	if err != nil {
		t.Fatal(err)
	}
	var m struct {
		Contributes struct {
			Rules []Decl `json:"rules"`
		} `json:"contributes"`
	}
	if err := json.Unmarshal(raw, &m); err != nil {
		t.Fatal(err)
	}
	s, err := Compile("pluxy/secret-guard", "Secret guard", m.Contributes.Rules, nil)
	if err != nil {
		t.Fatal(err)
	}
	key := "sk-" + strings.Repeat("Ab3", 10)
	got, e := applyBody(s, `{"messages":[{"role":"user","content":"use `+key+` for the call"}]}`)
	if e != nil {
		t.Fatal(e)
	}
	if strings.Contains(got, key) || !strings.Contains(got, "[key removed]") {
		t.Fatalf("body = %s", got)
	}
}

func TestFilterAcceptsTypicalKeyPatterns(t *testing.T) {
	s := mustSet(t,
		request("sk", `\bsk-[A-Za-z0-9_-]{20,200}`, "[x]"),
		request("ghp", `\bghp_[A-Za-z0-9]{36,250}`, "[x]"),
		reply("aws", `\bAKIA[A-Z0-9]{16}`, "[x]"),
		attempt("tag", map[string]string{"X-Team": "blue"}),
	)
	if err := s.Filter(); err != nil {
		t.Fatal(err)
	}
	empty, err := Compile("a/b", "B", nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := empty.Filter(); err != nil {
		t.Fatal(err)
	}
}

const slowOnItsOwnLiteral = `aaa[a]{0,120}[a]{0,120}b`

func TestFilterRefusesARuleThatIsSlowOnItsOwnLiteralRepeated(t *testing.T) {
	for name, decl := range map[string]Decl{
		"request": request("slowpoke", slowOnItsOwnLiteral, "[x]"),
		"reply":   reply("slowpoke", slowOnItsOwnLiteral, "[x]"),
	} {
		t.Run(name, func(t *testing.T) {
			expectAccepted(t, []Decl{decl}, nil)
			s := mustSet(t, request("fine", `\bsk-[A-Za-z0-9_-]{20,200}`, "[x]"), decl)
			err := s.Filter()
			if err == nil {
				t.Fatal("the filter accepted a rule that is slow on text that nearly matches it")
			}
			if !strings.Contains(err.Error(), "slowpoke") || !strings.Contains(err.Error(), "too slow") {
				t.Fatalf("error = %v, want one naming the rule and saying it is too slow", err)
			}
		})
	}
}
