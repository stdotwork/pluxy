package main

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"reflect"
	"slices"
	"strings"
	"testing"
)

type recordedRun struct {
	stdout, stderr string
	code           int
	calls          []seen
}

func vocabServer(t *testing.T) (*httptest.Server, func(args ...string) recordedRun) {
	t.Helper()
	var calls []seen
	replies := map[string]string{
		"POST /setup/scan":                           `{"scanning":false,"found":{"clients":[{"id":"codex","name":"Codex","installed":true,"state":"configured"},{"id":"pi","name":"Pi","installed":false,"state":"unconfigured"}]}}`,
		"GET /settings":                              `{"stale_clients":[{"id":"codex","name":"Codex","can_connect":true},{"id":"t3code","name":"T3 Code","can_connect":true,"quota_source":true}]}`,
		"GET /setup/quota-source":                    `{"url":"http://127.0.0.1:1/v0/quota","tools":[{"id":"t3code","name":"T3 Code","installed":true,"connected":false,"settings":"~/.t3/userdata/settings.json"}]}`,
		"POST /setup/quota-source/t3code/connect":    `{"tool":{"id":"t3code","name":"T3 Code","settings":"~/.t3/userdata/settings.json"},"change":"created"}`,
		"POST /setup/quota-source/t3code/disconnect": `{"tool":{"id":"t3code","name":"T3 Code","settings":"~/.t3/userdata/settings.json"},"change":"removed","key_removed":true}`,
		"POST /setup/clients/codex/test":             `{"result":{"ok":true,"tool":"codex","model":"m","status":200,"latency_ms":1200,"reply":"ok"}}`,
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path := strings.TrimPrefix(r.URL.Path, "/v0/management")
		body := new(bytes.Buffer)
		_, _ = body.ReadFrom(r.Body)
		calls = append(calls, seen{r.Method, path, r.Header.Get("If-Match"), body.String(), r.URL.Query()})
		w.Header().Set("Content-Type", "application/json")
		if reply, ok := replies[r.Method+" "+path]; ok {
			_, _ = w.Write([]byte(reply))
			return
		}
		_, _ = w.Write([]byte(`{}`))
	}))
	t.Cleanup(srv.Close)
	return srv, func(args ...string) recordedRun {
		calls = nil
		var out, errOut bytes.Buffer
		code := runCLI(args, &out, &errOut, func(k string) string {
			return map[string]string{"PLUXY_URL": srv.URL, "PLUXY_MANAGEMENT_KEY": "k"}[k]
		})
		return recordedRun{out.String(), errOut.String(), code, slices.Clone(calls)}
	}
}

func TestOldCommandNamesWorkExactlyAsTheNewOnes(t *testing.T) {
	_, run := vocabServer(t)
	for _, tc := range []struct {
		current, old string
		rest         [][]string
	}{
		{"tool", "client", [][]string{
			{"list"}, {"list", "--json"},
			{"show", "claude-code"}, {"show", "claude-code", "--json"}, {"show", "claude-code", "--model", "m", "--key-id", "k1"},
			{"show", "nosuch"}, {"show", "nosuch", "--json"}, {"show"}, {"show", "--json"},
			{"connect", "claude-code", "--model", "m", "--label", "laptop"}, {"connect", "--all"}, {"connect", "--all", "--json"},
			{"disconnect", "codex"}, {"disconnect"},
			{"test", "codex"}, {"test", "codex", "--json"}, {"test", "codex", "--model", "m"},
			{"list", "extra"}, {"bogus"}, {"--json"}, {},
		}},
		{"outside-tool", "quota-source", [][]string{
			{}, {"--json"},
			{"connect", "t3code"}, {"connect", "t3code", "--json"}, {"connect"},
			{"disconnect", "t3code"}, {"disconnect", "t3code", "--json"}, {"disconnect"},
		}},
	} {
		for _, rest := range tc.rest {
			now := run(append([]string{tc.current}, rest...)...)
			old := run(append([]string{tc.old}, rest...)...)
			if !reflect.DeepEqual(now, old) {
				t.Errorf("pluxy %s %v and pluxy %s %v differ:\nnew: %+v\nold: %+v", tc.current, rest, tc.old, rest, now, old)
			}
			if len(rest) > 0 && rest[0] != "--json" && rest[0] != "bogus" && now.stdout == "" && now.stderr == "" {
				t.Errorf("pluxy %s %v printed nothing", tc.current, rest)
			}
		}
	}

	if r := run("tool", "list"); r.code != exitOK || !strings.Contains(r.stdout, "codex") || len(r.calls) == 0 {
		t.Errorf("pluxy tool list: %+v", r)
	}
	if r := run("client", "show", "nosuch"); r.code != exitNotFound || !strings.Contains(r.stderr, `unknown coding tool "nosuch"`) {
		t.Errorf("pluxy client show nosuch: %+v", r)
	}
	if r := run("client", "show"); r.code != exitUsage || !strings.Contains(r.stderr, "usage: pluxy tool show <tool>") || !strings.Contains(r.stderr, "claude-code") {
		t.Errorf("pluxy client show: %+v", r)
	}
}

func TestHelpNamesToolAndOutsideToolAndNotesTheOldNames(t *testing.T) {
	var out, errOut bytes.Buffer
	if code := runHelp(nil, &out, &errOut, func(string) string { return "" }); code != exitOK {
		t.Fatalf("pluxy help: exit %d", code)
	}
	help := out.String()
	for _, want := range []string{"  tool list  ", "  tool connect [tool]  ", "  outside-tool  ", "  outside-tool connect <tool>  ", "also: pluxy client ... works as pluxy tool ...", "also: pluxy quota-source ... works as pluxy outside-tool ..."} {
		if !strings.Contains(help, want) {
			t.Errorf("pluxy help does not say %q", want)
		}
	}
	for _, not := range []string{"  client list", "  client connect", "  quota-source  ", "  quota-source connect"} {
		if strings.Contains(help, not) {
			t.Errorf("pluxy help still lists %q", not)
		}
	}
	for _, args := range [][]string{{"tool"}, {"client"}} {
		out.Reset()
		errOut.Reset()
		code := runCLI(args, &out, &errOut, func(string) string { return "" })
		if code != exitOK || !strings.Contains(out.String(), "usage: pluxy tool <command>") || !strings.Contains(out.String(), "tool test <tool>") || !strings.Contains(out.String(), "also: pluxy client ...") {
			t.Errorf("pluxy %v: exit %d, %q, %q", args, code, out.String(), errOut.String())
		}
	}
	out.Reset()
	if code := runHelp([]string{"client"}, &out, &errOut, func(string) string { return "" }); code != exitOK || !strings.Contains(out.String(), "  tool test <tool>") || strings.Contains(out.String(), "  client ") {
		t.Errorf("pluxy help client: exit %d, %q", code, out.String())
	}
	out.Reset()
	if code := runHelp([]string{"client", "list"}, &out, &errOut, func(string) string { return "" }); code != exitOK || !strings.Contains(out.String(), "tool list") {
		t.Errorf("pluxy help client list: exit %d, %q", code, out.String())
	}
}

func TestEveryRenamedGroupHasItsOldNameAsAnAliasOfEachCommand(t *testing.T) {
	for _, g := range renamedGroups {
		n := 0
		for _, c := range commands {
			head, rest, _ := strings.Cut(c.words, " ")
			if head != g.current {
				continue
			}
			n++
			want := strings.TrimSpace(g.old + " " + rest)
			if !slices.Contains(c.aliases, want) {
				t.Errorf("pluxy %s has no alias %q", c.words, want)
			}
		}
		if n == 0 {
			t.Errorf("no command in the group %s", g.current)
		}
	}
}

func TestCompletionOffersTheNewNamesAndFollowsTheOldOnes(t *testing.T) {
	for line, want := range map[string][]string{
		"pluxy to":                {"tool"},
		"pluxy out":               {"outside-tool"},
		"pluxy tool ":             {"list", "show", "connect", "disconnect", "test"},
		"pluxy client ":           {"list", "show", "connect", "disconnect", "test"},
		"pluxy outside-tool ":     {"connect", "disconnect"},
		"pluxy quota-source ":     {"connect", "disconnect"},
		"pluxy tool connect --":   {"--all", "--model", "--label"},
		"pluxy client connect --": {"--all", "--model", "--label"},
		"pluxy client test --":    {"--model", "--key-id"},
	} {
		got := completions(line)
		for _, w := range want {
			if !slices.Contains(got, w) {
				t.Errorf("completions(%q) = %v, want %q among them", line, got, w)
			}
		}
	}
	for _, hidden := range []string{"client", "quota-source"} {
		if got := completions("pluxy " + hidden[:2]); slices.Contains(got, hidden) {
			t.Errorf("the old name %q is offered: %v", hidden, got)
		}
	}
}
