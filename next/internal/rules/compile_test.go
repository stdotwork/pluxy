package rules

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
)

func str(s string) *string { return &s }

func request(id, match, replace string) Decl {
	return Decl{ID: id, Phase: PhaseRequest, Match: match, Replace: str(replace), OnError: OnErrorPass}
}

func reply(id, match, replace string) Decl {
	return Decl{ID: id, Phase: PhaseReply, Match: match, Replace: str(replace), OnError: OnErrorPass}
}

func refusing(id, match, message string) Decl {
	return Decl{ID: id, Phase: PhaseRequest, Match: match, Refuse: message, OnError: OnErrorPass}
}

func attempt(id string, set map[string]string, remove ...string) Decl {
	return Decl{ID: id, Phase: PhaseAttempt, SetHeaders: set, RemoveHeaders: remove}
}

func intp(n int) *int { return &n }

func expectRefused(t *testing.T, decls []Decl, budget *int, want ...string) {
	t.Helper()
	err := Check(decls, budget)
	if err == nil {
		t.Fatalf("Check accepted %+v, want an error containing %q", decls, want)
	}
	for _, w := range want {
		if !strings.Contains(err.Error(), w) {
			t.Fatalf("error %q does not contain %q", err, w)
		}
	}
	if _, cerr := Compile("acme/x", "Acme", decls, budget); cerr == nil {
		t.Fatalf("Compile accepted %+v that Check refused", decls)
	}
}

func expectAccepted(t *testing.T, decls []Decl, budget *int) {
	t.Helper()
	if err := Check(decls, budget); err != nil {
		t.Fatalf("Check refused %+v: %v", decls, err)
	}
}

func TestRuleIDs(t *testing.T) {
	for _, id := range []string{"", "A", "Aa", "-a", "_a", "a b", "a.b", "a/b", "é", strings.Repeat("a", 65)} {
		t.Run(fmt.Sprintf("refuses %q", id), func(t *testing.T) {
			expectRefused(t, []Decl{request(id, "sk-abc", "x")}, nil, "contributes.rules[0]", "id must be")
		})
	}
	for _, id := range []string{"a", "0", "9a", "a-b_c", "a_", "a-", strings.Repeat("a", 64)} {
		t.Run(fmt.Sprintf("accepts %q", id), func(t *testing.T) {
			expectAccepted(t, []Decl{request(id, "sk-abc", "x")}, nil)
		})
	}
}

func TestRuleIDsAreUniqueInAPackage(t *testing.T) {
	expectRefused(t, []Decl{request("same", "sk-abc", "x"), reply("same", "sk-abd", "y")}, nil, "contributes.rules[1]", `"same" is used twice`)
}

func TestAtMostSixtyFourRules(t *testing.T) {
	var decls []Decl
	for i := range 64 {
		decls = append(decls, request(fmt.Sprintf("r%d", i), fmt.Sprintf("key%d-[0-9]{2}", i), "x"))
	}
	expectAccepted(t, decls, nil)
	decls = append(decls, request("r64", "key64-[0-9]{2}", "x"))
	expectRefused(t, decls, nil, "more than 64 rules")
}

func TestUnknownFieldsInARuleAreRefused(t *testing.T) {
	good := `{"id":"a","phase":"request","match":"sk-abc","replace":"x","on_error":"pass"}`
	var d Decl
	if err := json.Unmarshal([]byte(good), &d); err != nil {
		t.Fatalf("a known rule: %v", err)
	}
	for _, extra := range []string{`"replacement":"x"`, `"flags":"i"`} {
		bad := strings.Replace(good, `"id":"a"`, `"id":"a",`+extra, 1)
		var d Decl
		err := json.Unmarshal([]byte(bad), &d)
		if err == nil || !strings.Contains(err.Error(), "unknown field") {
			t.Errorf("%s: error %v, want an unknown field refusal", bad, err)
		}
	}
	var list []Decl
	if err := json.Unmarshal([]byte(`[`+good+`,{"id":"b","phase":"request","match":"sk-abd","replace":"x","on_error":"pass","extra":1}]`), &list); err == nil {
		t.Error("a list holding a rule with an unknown field was accepted")
	}
}

func TestRequestAndReplyRulesNeedMatchOnErrorAndOneAction(t *testing.T) {
	for _, phase := range []string{PhaseRequest, PhaseReply} {
		ok := Decl{ID: "a", Phase: phase, Match: "sk-abc", Replace: str("x"), OnError: OnErrorPass}
		expectAccepted(t, []Decl{ok}, nil)

		noMatch := ok
		noMatch.Match = ""
		expectRefused(t, []Decl{noMatch}, nil, "(a)", "match is empty")

		for _, onError := range []string{"", "ignore", "Pass"} {
			bad := ok
			bad.OnError = onError
			expectRefused(t, []Decl{bad}, nil, "(a)", "on_error must be pass or refuse")
		}
		refuse := ok
		refuse.OnError = OnErrorRefuse
		expectAccepted(t, []Decl{refuse}, nil)

		neither := ok
		neither.Replace = nil
		expectRefused(t, []Decl{neither}, nil, "(a)", "replace")

		both := ok
		both.Refuse = "no"
		expectRefused(t, []Decl{both}, nil, "(a)", "not both")
	}
}

func TestReplaceIsValidUTF8OfAtMost256Bytes(t *testing.T) {
	expectAccepted(t, []Decl{request("a", "sk-abc", "")}, nil)
	expectAccepted(t, []Decl{request("a", "sk-abc", strings.Repeat("x", 256))}, nil)
	expectAccepted(t, []Decl{request("a", "sk-abc", strings.Repeat("é", 128))}, nil)
	expectRefused(t, []Decl{request("a", "sk-abc", strings.Repeat("x", 257))}, nil, "(a)", "at most 256 bytes")
	expectRefused(t, []Decl{request("a", "sk-abc", strings.Repeat("é", 129))}, nil, "(a)", "at most 256 bytes")
	expectRefused(t, []Decl{request("a", "sk-abc", "bad \xff byte")}, nil, "(a)", "valid UTF-8")
}

func TestRefuseIsOneLineOfAtMost300CharactersAndForRequestsOnly(t *testing.T) {
	expectAccepted(t, []Decl{refusing("a", "sk-abc", strings.Repeat("a", 300))}, nil)
	expectAccepted(t, []Decl{refusing("a", "sk-abc", strings.Repeat("é", 300))}, nil)
	expectRefused(t, []Decl{refusing("a", "sk-abc", strings.Repeat("a", 301))}, nil, "(a)", "300 characters")
	expectRefused(t, []Decl{refusing("a", "sk-abc", "two\nlines")}, nil, "(a)", "one line")
	expectRefused(t, []Decl{refusing("a", "sk-abc", "tab\there")}, nil, "(a)", "one line")
	r := refusing("a", "sk-abc", "no")
	r.Phase = PhaseReply
	expectRefused(t, []Decl{r}, nil, "(a)", "request rules")
}

func TestMatchPatternRefusals(t *testing.T) {
	for name, tc := range map[string]struct{ match, want string }{
		"caret":                      {`^sk-abc`, "must not use ^"},
		"dollar":                     {`sk-abc$`, "must not use ^"},
		"begin text":                 {`\Ask-abc`, "must not use ^"},
		"end text":                   {`sk-abc\z`, "must not use ^"},
		"anchor inside a group":      {`sk-(?:abc|^def)`, "must not use ^"},
		"multi-line caret":           {`(?m)^sk-abc`, "must not use ^"},
		"not a pattern":              {`sk-(abc`, "not a valid pattern"},
		"backreference":              {`sk-(abc)\1`, "not a valid pattern"},
		"literal of two bytes":       {`sk[a-z]{5}`, "at least 3 fixed characters"},
		"literal of two after \\b":   {`\bsk[a-z]{5}`, "at least 3 fixed characters"},
		"no literal":                 {`[a-z]{5}sk-`, "at least 3 fixed characters"},
		"case-insensitive":           {`(?i)sk-[a-z]{5}`, "at least 3 fixed characters"},
		"case-insensitive after \\b": {`\b(?i:sk-)[a-z]{5}`, "at least 3 fixed characters"},
		"star":                       {`sk-[a-z]*`, "any length"},
		"plus":                       {`sk-[a-z]+`, "any length"},
		"open range":                 {`sk-[a-z]{5,}`, "any length"},
		"star in a group":            {`sk-(?:ab)*c`, "any length"},
		"longest match 257":          {`sk-[a-z]{254}`, "up to 257 bytes"},
		"longest match through alt":  {`sk-(?:[a-z]{10}|[a-z]{300})`, "up to 303 bytes"},
		"multi-byte class":           {`sk-[é]{127}`, "up to 257 bytes"},
		"too many instructions":      {`sk-(?:[a-z]{100}|[A-Z]{100}|[0-9]{100}|[_.]{100}|[!@]{100}|[#$]{100})`, "instructions"},
	} {
		t.Run(name, func(t *testing.T) {
			expectRefused(t, []Decl{request("first", "key-abc", "x"), request("second", tc.match, "x")}, nil, "contributes.rules[1] (second)", tc.want)
		})
	}
}

func TestMatchPatternsThatAreAccepted(t *testing.T) {
	for name, match := range map[string]string{
		"literal only":             `sk-abc`,
		"leading word boundary":    `\bsk-[A-Za-z0-9_-]{20,200}`,
		"word boundary in a group": `(\bsk-)[a-z]{3}`,
		"longest match 256":        `sk-[a-z]{253}`,
		"bounded alternation":      `sk-(?:live|test)-[a-z]{4,20}`,
		"literal of three":         `abc[0-9]{3}`,
		"optional tail":            `sk-abc(?:[0-9]{3})?`,
		"word boundary inside":     `sk-abc\b`,
		"multi-byte literal":       `sk-é[a-z]{3}`,
		"folded case in the tail":  `sk-abc(?i:[a-z]{3})`,
		"slow but within limits":   `sk-[0-9]{0,120}[0-9]{0,120}x`,
	} {
		t.Run(name, func(t *testing.T) {
			expectAccepted(t, []Decl{request("a", match, "x")}, nil)
		})
	}
}

func TestEachRefusalNamesTheRuleByPositionAndID(t *testing.T) {
	err := Check([]Decl{request("one", "key-abc", "x"), request("two", "key-abd", "x"), request("three", `^key-abe`, "x")}, nil)
	if err == nil || !strings.Contains(err.Error(), "contributes.rules[2] (three)") {
		t.Fatalf("error = %v", err)
	}
}

func TestAttemptRulesTakeOnlyHeaders(t *testing.T) {
	expectAccepted(t, []Decl{attempt("a", map[string]string{"X-Team": "blue"})}, nil)
	expectAccepted(t, []Decl{attempt("a", nil, "X-Team")}, nil)
	expectAccepted(t, []Decl{attempt("a", map[string]string{"X-Team": "blue"}, "X-Other")}, nil)

	expectRefused(t, []Decl{attempt("a", nil)}, nil, "(a)", "needs set_headers or remove_headers")
	expectRefused(t, []Decl{attempt("a", map[string]string{})}, nil, "(a)", "needs set_headers or remove_headers")

	withMatch := attempt("a", map[string]string{"X-Team": "blue"})
	withMatch.Match = "sk-abc"
	expectRefused(t, []Decl{withMatch}, nil, "(a)", "match, replace and refuse")
	withReplace := attempt("a", map[string]string{"X-Team": "blue"})
	withReplace.Replace = str("x")
	expectRefused(t, []Decl{withReplace}, nil, "(a)", "match, replace and refuse")
	withRefuse := attempt("a", map[string]string{"X-Team": "blue"})
	withRefuse.Refuse = "no"
	expectRefused(t, []Decl{withRefuse}, nil, "(a)", "match, replace and refuse")
	withOnError := attempt("a", map[string]string{"X-Team": "blue"})
	withOnError.OnError = OnErrorPass
	expectRefused(t, []Decl{withOnError}, nil, "(a)", "no on_error")

	onRequest := request("a", "sk-abc", "x")
	onRequest.SetHeaders = map[string]string{"X-Team": "blue"}
	expectRefused(t, []Decl{onRequest}, nil, "(a)", "belong to attempt rules")
	onReply := reply("a", "sk-abc", "x")
	onReply.RemoveHeaders = []string{"X-Team"}
	expectRefused(t, []Decl{onReply}, nil, "(a)", "belong to attempt rules")
}

func TestAttemptRulesSetAndRemoveAtMostSixteenHeaders(t *testing.T) {
	set := map[string]string{}
	var remove []string
	for i := range 8 {
		set[fmt.Sprintf("X-Set-%d", i)] = "v"
		remove = append(remove, fmt.Sprintf("X-Remove-%d", i))
	}
	expectAccepted(t, []Decl{attempt("a", set, remove...)}, nil)
	expectRefused(t, []Decl{attempt("a", set, append(remove, "X-Remove-8")...)}, nil, "(a)", "at most 16 headers")
}

func TestAttemptRulesRefuseHeadersCoreOwns(t *testing.T) {
	for _, name := range []string{"Host", "Content-Length", "Transfer-Encoding", "Connection", "host"} {
		expectRefused(t, []Decl{attempt("a", map[string]string{name: "x"})}, nil, "(a)")
		expectRefused(t, []Decl{attempt("a", nil, name)}, nil, "(a)")
	}
}

func TestAttemptRulesRefuseHeadersThatCarryCredentials(t *testing.T) {
	for _, name := range []string{"Authorization", "authorization", "X-Api-Key", "Proxy-Authorization", "X-Goog-Api-Key", "Cookie"} {
		expectRefused(t, []Decl{attempt("a", map[string]string{name: "x"})}, nil, "(a)", "credentials")
		expectRefused(t, []Decl{attempt("a", nil, name)}, nil, "(a)", "credentials")
	}
}

func TestAttemptRulesRefuseCopyingAClientHeader(t *testing.T) {
	expectRefused(t, []Decl{attempt("a", map[string]string{"X-Team": "$X-Client-Team"})}, nil, "(a)", "$Name")
	expectRefused(t, []Decl{attempt("a", map[string]string{"X-Team": "$"})}, nil, "(a)")
}

func TestAttemptRulesRefuseANameSetAndRemovedOrRemovedTwice(t *testing.T) {
	expectRefused(t, []Decl{attempt("a", map[string]string{"X-Team": "blue"}, "x-team")}, nil, "(a)", "named twice")
	expectRefused(t, []Decl{attempt("a", nil, "X-Team", "x-team")}, nil, "(a)", "named twice")
	expectRefused(t, []Decl{attempt("a", nil, "X-Team", "X-Team")}, nil, "(a)", "named twice")
}

func TestRulesBudget(t *testing.T) {
	decls := []Decl{request("a", "sk-abc", "x")}
	for _, ms := range []int{1, 50, 2000} {
		expectAccepted(t, decls, intp(ms))
	}
	for _, ms := range []int{-1, 0, 2001, 100000} {
		expectRefused(t, decls, intp(ms), "rules_budget_ms must be 1 to 2000")
	}
	s, err := Compile("acme/x", "Acme", decls, nil)
	if err != nil {
		t.Fatal(err)
	}
	if got := s.Status().BudgetMS; got != 50 {
		t.Errorf("default budget = %d ms, want 50", got)
	}
	s, err = Compile("acme/x", "Acme", decls, intp(7))
	if err != nil {
		t.Fatal(err)
	}
	if got := s.Status().BudgetMS; got != 7 {
		t.Errorf("budget = %d ms, want 7", got)
	}
}

func TestCompilingNothingGivesASetWithNoSteps(t *testing.T) {
	s, err := Compile("acme/x", "Acme", nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if st := s.Steps(); len(st.Body)+len(st.ReplyEdit)+len(st.Attempt) != 0 {
		t.Fatalf("steps = %+v", st)
	}
}

func TestStepsAreOnlyThoseThePackageHas(t *testing.T) {
	s, err := Compile("acme/x", "Acme", []Decl{request("a", "sk-abc", "x")}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if st := s.Steps(); len(st.Body) != 1 || len(st.ReplyEdit) != 0 || len(st.Attempt) != 0 {
		t.Fatalf("request-only steps = %+v", st)
	}
	s, err = Compile("acme/x", "Acme", []Decl{reply("a", "sk-abc", "x"), attempt("b", map[string]string{"X-Team": "blue"})}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if st := s.Steps(); len(st.Body) != 0 || len(st.ReplyEdit) != 1 || len(st.Attempt) != 1 {
		t.Fatalf("reply and attempt steps = %+v", st)
	}
}
