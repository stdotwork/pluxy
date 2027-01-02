package main

import (
	"bytes"
	"encoding/json"
	"io"
	"math"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stdotwork/pluxy/internal/packages"
	"github.com/stdotwork/pluxy/internal/route"
	"github.com/stdotwork/pluxy/internal/usage"
	"github.com/stdotwork/pluxy/management"
	"github.com/stdotwork/pluxy/sdk/protocol"
)

func onTerminal(t *testing.T, width int) {
	t.Helper()
	before := screenOf
	screenOf = func(io.Writer, func(string) string) screen { return screen{width: width, height: 40} }
	t.Cleanup(func() { screenOf = before })
}

func TestKeyListShowsOnlyRecordedEndTimes(t *testing.T) {
	at := time.Unix(0, 0)
	k := management.ClientKey{ID: "guest", Label: "Sam", EndsAt: &at, Ended: true}
	if got := keyEnds(k); got != "ended" {
		t.Errorf("plain key list: %q", got)
	}
	ended := time.Date(2027, 1, 2, 14, 15, 16, 0, time.Local)
	o := &overview{at: ended}
	list := func() string { return plainLines(o.keyLines([]management.ClientKey{k}, 120)) }
	if got := list(); !strings.Contains(got, "ended") || strings.Contains(got, "1970") || strings.Contains(got, "1969") {
		t.Errorf("terminal key list: %q", got)
	}
	k.EndedAt = &ended
	if got := keyEnds(k); got != "ended 2027-01-02 14:15:16" {
		t.Errorf("plain key list: %q", got)
	}
	if got := list(); !strings.Contains(got, "ended 14:15") {
		t.Errorf("terminal key list: %q", got)
	}
}

func TestLiveRedrawsAfterZeroHeightResize(t *testing.T) {
	var out bytes.Buffer
	v := &live{x: &invocation{stdout: &out, client: &management.Client{}}, seen: &overview{}}
	size := screen{width: 80, height: 24}
	before := screenOf
	screenOf = func(io.Writer, func(string) string) screen { return size }
	t.Cleanup(func() { screenOf = before })
	v.draw()
	out.Reset()
	size.height = 0
	v.draw()
	if out.Len() != 0 {
		t.Fatal("drew rows on a terminal with no height")
	}
	size.height = 24
	v.draw()
	if !strings.Contains(out.String(), "pluxy") {
		t.Fatalf("missing dashboard after resize: %q", out.String())
	}
}

type peopleCore struct {
	srv      *httptest.Server
	mu       sync.Mutex
	accounts []management.Account
	safeMode bool
	patched  []string
}

func newPeopleCore(t *testing.T, accounts ...management.Account) *peopleCore {
	t.Helper()
	f := &peopleCore{accounts: accounts}
	f.srv = httptest.NewServer(http.HandlerFunc(f.serve))
	t.Cleanup(f.srv.Close)
	return f
}

func (f *peopleCore) serve(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	reply := func(v any) { _ = json.NewEncoder(w).Encode(v) }
	if f.safeMode {
		w.Header().Set(management.SafeModeHeader, "true")
	}
	path := strings.TrimPrefix(r.URL.Path, management.Prefix)
	id, one := strings.CutPrefix(path, "/accounts/")
	switch {
	case path == "/accounts":
		reply(management.AccountsReply{Accounts: f.accounts})
	case path == "/status":
		reply(management.Status{Version: "v9", SafeMode: f.safeMode})
	case one:
		at := slices.IndexFunc(f.accounts, func(a management.Account) bool { return a.ID == id })
		if at < 0 {
			w.WriteHeader(http.StatusNotFound)
			reply(map[string]any{"error": map[string]string{"code": "not_found", "message": "no account " + id}})
			return
		}
		if r.Method == http.MethodPatch {
			var in struct {
				Disabled *bool `json:"disabled"`
				Priority *int  `json:"priority"`
			}
			body, _ := io.ReadAll(r.Body)
			_ = json.Unmarshal(body, &in)
			f.patched = append(f.patched, id+" "+strings.TrimSpace(string(body)))
			if in.Disabled != nil {
				f.accounts[at].Disabled = *in.Disabled
			}
			if in.Priority != nil {
				f.accounts[at].Priority = *in.Priority
			}
		}
		reply(management.AccountReply{Account: f.accounts[at]})
	default:
		w.WriteHeader(http.StatusNotFound)
		reply(map[string]any{"error": map[string]string{"code": "unknown", "message": "nothing here"}})
	}
}

func (f *peopleCore) run(args ...string) (string, string, int) {
	var out, errOut bytes.Buffer
	env := func(k string) string {
		return map[string]string{"PLUXY_URL": f.srv.URL, "PLUXY_MANAGEMENT_KEY": "k"}[k]
	}
	code := runCLIWithInput(args, strings.NewReader(""), &out, &errOut, env, false)
	return out.String(), errOut.String(), code
}

func person(id, name, provider string, more ...func(*management.Account)) management.Account {
	a := management.Account{ID: id, Name: name, Extension: "pluxy/" + provider, Kind: "oauth", Health: management.Health{State: management.HealthOK}}
	for _, m := range more {
		m(&a)
	}
	return a
}

func in(state, action string) func(*management.Account) {
	return func(a *management.Account) { a.Health = management.Health{State: state, Action: action} }
}

func TestAccountsAnswerToTheirNames(t *testing.T) {
	f := newPeopleCore(t, person("claude-9f", "Side project", "claude"), person("codex-1", "Spare", "codex"), person("claude-2", "Spare", "claude"))
	for _, said := range []string{"claude-9f", "Side project", "side-project", "SIDE PROJECT"} {
		out, errOut, code := f.run("off", said)
		if code != exitOK || !strings.Contains(out, "Side project is off") || !strings.Contains(out, "pluxy on "+quoteArg(said)) {
			t.Errorf("off %q = %d, %q, %q", said, code, out, errOut)
		}
	}
	if want := `claude-9f {"disabled":true}`; !slices.Contains(f.patched, want) {
		t.Errorf("patched %q, want %s", f.patched, want)
	}
	sent := len(f.patched)
	if _, errOut, code := f.run("off", "spare"); code != exitUsage || !strings.Contains(errOut, "2 accounts are named") || !strings.Contains(errOut, "Claude: claude-2") {
		t.Errorf("an ambiguous name = %d, %q", code, errOut)
	}
	if _, errOut, code := f.run("off", "side-projct"); code != exitNotFound || !strings.Contains(errOut, "did you mean side-project?") {
		t.Errorf("a mistyped name = %d, %q", code, errOut)
	}
	if len(f.patched) != sent {
		t.Errorf("a name pluxy could not place changed an account: %q", f.patched[sent:])
	}
}

func TestUseRanksOnlyAccountsThatTakeRequests(t *testing.T) {
	f := newPeopleCore(t,
		person("retired", "Retired", "gemini", func(a *management.Account) { a.Disabled, a.Priority = true, 20 }),
		person("office", "Office", "gemini", func(a *management.Account) { a.Priority = 10 }),
		person("research", "Research", "gemini", func(a *management.Account) { a.Priority = 10 }),
		person("check", "Check only", "gemini", func(a *management.Account) { a.QuotaOnly, a.Priority = true, 5 }),
		person("home", "Home", "gemini"),
		person("production", "Production", "gemini", func(a *management.Account) { a.Kind = "service_account" }),
		person("team", "Team", "custom", func(a *management.Account) { a.Kind = "enterprise_login" }),
		person("personal", "Personal", "gemini", func(a *management.Account) { a.Kind = "api_key" }))
	out, errOut, code := f.run("use")
	if code != exitOK || errOut != "" {
		t.Fatalf("use: exit %d, %s%s", code, out, errOut)
	}
	said := strings.Join(strings.Fields(out), " ")
	mustContain(t, "use", said, "Gemini subscriptions Retired", "1 Office", "1 Research", "2 Home",
		"Gemini service accounts 1 Production", "Gemini API keys 1 Personal", "enterprise login 1 Team")
}

func TestUseDistinguishesLongAccountNames(t *testing.T) {
	const prefix = "Melbourne and Tokyo engineering 日本開発チーム データサイエンス 機械学習 研究環境 "
	f := newPeopleCore(t, person("office", prefix+"開発本部", "claude"), person("research", prefix+"技術本部", "claude"))
	for _, width := range []int{60, 80} {
		onTerminal(t, width)
		out, errOut, code := f.run("use")
		if code != exitOK || errOut != "" {
			t.Fatalf("use: exit %d, %s%s", code, out, errOut)
		}
		mustContain(t, "use", out, "開発本部", "技術本部")
		for _, row := range strings.Split(out, "\n") {
			if textWidth(row) > width {
				t.Errorf("at %d columns: %q is too wide", width, row)
			}
		}
	}
}

func TestUsePutsAnAccountFirst(t *testing.T) {
	f := newPeopleCore(t,
		person("a", "Work", "claude", func(a *management.Account) { a.Priority = 20 }),
		person("b", "Home", "claude"), person("c", "Off", "claude", func(a *management.Account) { a.Disabled = true }), person("d", "Other", "codex", func(a *management.Account) { a.Priority = 90 }))
	out, errOut, code := f.run("use", "home")
	if code != exitOK || !strings.Contains(out, "Home now goes first for Claude") || !strings.Contains(out, "Work take over") || !strings.Contains(out, "pluxy account set home priority=0") {
		t.Fatalf("use home = %d, %q, %q", code, out, errOut)
	}
	if want := []string{`b {"priority":30}`}; !slices.Equal(f.patched, want) {
		t.Errorf("patched %q, want %q", f.patched, want)
	}
	if _, errOut, code := f.run("use", "off"); code != exitChange || !strings.Contains(errOut, "pluxy on off") {
		t.Errorf("use of an account that is off = %d, %q", code, errOut)
	}
}

func TestUseAtMaximumPriority(t *testing.T) {
	f := newPeopleCore(t,
		person("a", "Work", "claude", func(a *management.Account) { a.Priority = math.MaxInt - 1 }),
		person("b", "Home", "claude"))
	if _, errOut, code := f.run("use", "home"); code != exitOK || f.accounts[1].Priority != math.MaxInt {
		t.Errorf("use home = %d, %q, priority %d, want %d", code, errOut, f.accounts[1].Priority, math.MaxInt)
	}
	if _, errOut, code := f.run("use", "work"); code != exitChange || !strings.Contains(errOut, "maximum priority") || len(f.patched) != 1 {
		t.Errorf("use work = %d, %q, patches %q, want refusal without another change", code, errOut, f.patched)
	}
}

func TestStatusIsForPeopleOnlyOnATerminal(t *testing.T) {
	f := newPeopleCore(t, person("claude-9f", "Work", "claude"), person("x", "Old laptop", "codex", in(management.HealthNeedsLogin, management.ActionSignIn)))
	piped, _, _ := f.run("status")
	onTerminal(t, 80)
	shown, errOut, code := f.run("status")
	for _, want := range []string{"ChatGPT (Codex) account Old laptop needs you to sign in again", "→ pluxy account login old-laptop", "● Claude\n  Work "} {
		if !strings.Contains(shown, want) {
			t.Errorf("status on a terminal lacks %q (exit %d, %q):\n%s", want, code, errOut, shown)
		}
		if strings.Contains(piped, want) {
			t.Errorf("status in a pipe has %q:\n%s", want, piped)
		}
	}
	if detailed, _, _ := f.run("status", "--details"); detailed != piped {
		t.Errorf("status --details differs from status in a pipe:\n%s\n%s", detailed, piped)
	}
}

func TestSafeModeNeedsANewLaunch(t *testing.T) {
	f := newPeopleCore(t, person("work", "Work", "claude"))
	f.mu.Lock()
	f.safeMode = true
	f.mu.Unlock()
	out, errOut, code := f.run("doctor", "--json")
	var report struct{ Findings []finding }
	if err := json.Unmarshal([]byte(out), &report); err != nil || code != exitFailed {
		t.Fatalf("doctor: exit %d, %v, %s%s", code, err, out, errOut)
	}
	if !slices.ContainsFunc(report.Findings, func(f finding) bool {
		return f.State == findingProblem && strings.Contains(f.Why, "-safe-mode") && f.Fix == ""
	}) || strings.Contains(out, "can take a request now") {
		t.Errorf("doctor in safe mode: %s", out)
	}
	onTerminal(t, 80)
	out, errOut, code = f.run("status")
	if code != exitOK || !strings.Contains(out, "-safe-mode") || strings.Contains(out, "pluxy restart") || !strings.Contains(out, "paused in safe mode") {
		t.Errorf("status in safe mode: exit %d, %s%s", code, out, errOut)
	}
	for _, args := range [][]string{{"account", "list"}, {"account", "show", "work"}} {
		out, errOut, code := f.run(args...)
		if code != exitOK || !strings.Contains(out, "paused in safe mode") || strings.Contains(out, "ready") {
			t.Errorf("%v in safe mode: exit %d, %s%s", args, code, out, errOut)
		}
	}
}

func TestAccountShowKeepsStateAfterLongNames(t *testing.T) {
	f := newPeopleCore(t, person("work", strings.Repeat("国際開発部", 12)+"本社", "claude"))
	for _, safe := range []bool{false, true} {
		f.mu.Lock()
		f.safeMode = safe
		f.mu.Unlock()
		want := "ready"
		if safe {
			want = "paused in safe mode"
		}
		for _, width := range []int{60, 80, 120} {
			onTerminal(t, width)
			out, errOut, code := f.run("account", "show", "work")
			if code != exitOK || errOut != "" || strings.Count(out, want) != 1 || !strings.Contains(out, "国際開発部") {
				t.Errorf("at %d columns want %q once, exit %d, %s%s", width, want, code, out, errOut)
			}
			for _, row := range strings.Split(out, "\n") {
				if textWidth(row) > width {
					t.Errorf("at %d columns: %q is too wide", width, row)
				}
			}
		}
	}
}

func TestLinesFitTheTerminal(t *testing.T) {
	now := time.Date(2026, 3, 1, 12, 0, 0, 0, time.UTC)
	long := strings.Repeat("家のアカウント🚀", 9)
	o := &overview{at: now, status: management.Status{SafeMode: true, Notices: []string{strings.Repeat("unbroken", 40)}}, accounts: []management.Account{
		person("a", long, "claude", in(management.HealthNeedsLogin, management.ActionSignIn)), person("b", strings.Repeat("x", 200), "codex"), person("c", "Esc\x1b[2Jape", "xai"),
	}}
	o.handles = namedAccounts(o.accounts)
	for width := 30; width <= 140; width++ {
		for _, l := range o.lines(width, "http://127.0.0.1:8330") {
			if l.width() > width {
				t.Fatalf("at %d columns a line takes %d: %q", width, l.width(), l.plain())
			}
			if s := (screen{width: width}).render(l); strings.ContainsRune(s, '\x1b') {
				t.Fatalf("a name reached the terminal unescaped: %q", s)
			}
		}
	}
}

func TestWrapKeepsEveryWord(t *testing.T) {
	said := "pluxy keeps using the settings from before, because /a/very/long/path/that/does/not/fit/on/one/line.json has a mistake"
	for width := 5; width < 130; width++ {
		var got strings.Builder
		for _, l := range text(said).wrap(width) {
			if l.width() > width {
				t.Fatalf("at %d: %q takes %d", width, l.plain(), l.width())
			}
			got.WriteString(l.plain())
		}
		if unspaced(got.String()) != unspaced(said) {
			t.Fatalf("at %d the words changed: %q", width, got.String())
		}
	}
}

func unspaced(s string) string { return strings.ReplaceAll(s, " ", "") }

func TestOneCauseIsOneProblem(t *testing.T) {
	now := time.Date(2026, 3, 1, 12, 0, 0, 0, time.UTC)
	signIn := in(management.HealthNeedsLogin, management.ActionSignIn)
	back := now.Add(90 * time.Minute)
	usedUp := func(a *management.Account) {
		a.Health = management.Health{State: management.HealthExhausted, Until: &back}
	}
	o := &overview{at: now, accounts: []management.Account{person("a", "One", "claude", signIn), person("b", "Two", "claude", signIn),
		person("c", "Three", "claude", func(a *management.Account) { signIn(a); a.Disabled = true }), person("d", "Grok", "xai", usedUp), person("e", "Main", "codex", usedUp), person("f", "Spare", "codex")}}
	o.handles = namedAccounts(o.accounts)
	var got []string
	for _, p := range o.problems() {
		got = append(got, p.title+" | "+p.command())
	}
	want := []string{"2 Claude accounts: needs sign-in | pluxy account login one", "Grok (xAI) is used up | pluxy account add pluxy/xai"}
	if !slices.Equal(got, want) {
		t.Errorf("problems:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

func TestMixedAccountProblemsKeepTheSignInFix(t *testing.T) {
	now := time.Date(2026, 3, 1, 12, 0, 0, 0, time.UTC)
	back := now.Add(90 * time.Minute)
	o := &overview{at: now, accounts: []management.Account{
		person("a", "Work", "claude", func(a *management.Account) {
			a.Health = management.Health{State: management.HealthExhausted, Until: &back}
		}),
		person("b", "Home", "claude", in(management.HealthNeedsLogin, management.ActionSignIn)),
	}}
	o.handles = namedAccounts(o.accounts)
	var report strings.Builder
	for _, l := range problemLines(o.problems(), 100) {
		report.WriteString(l.plain() + "\n")
	}
	got := report.String()
	if !strings.Contains(got, "pluxy account login home") || !strings.Contains(got, "Work") || !strings.Contains(got, "in 1h 30m") ||
		strings.Contains(got, "Every account") || strings.Contains(got, "Claude is used up") || strings.Contains(got, "pluxy account add") {
		t.Errorf("mixed accounts:\n%s", got)
	}
}

func TestEveryFixIsACommand(t *testing.T) {
	var out []problem
	for _, action := range []string{management.ActionSignIn, management.ActionNewKey, management.ActionEditConfig, management.ActionCheckProvider, management.ActionInstallExtension,
		management.ActionEnableExtension, management.ActionCheckExtension, management.ActionCheckHome, ""} {
		out = append(out, accountProblem(person("a", "One", "claude", in(management.HealthBroken, action)), "one"))
	}
	o := &overview{status: management.Status{SafeMode: true, FirstRun: true, ListenAfterRestart: "x", Desired: management.Revision{Error: "x"}, LinkRequests: []management.LinkRequest{{Name: "n", Match: "a b"}}}}
	for _, p := range append(out, o.problems()...) {
		if len(p.fix) == 0 {
			continue
		}
		if cmd, _ := find(p.fix); cmd == nil {
			t.Errorf("%q: no command %q", p.title, p.command())
		}
	}
}

func TestErrorsOnATerminalSayWhatToRun(t *testing.T) {
	for _, c := range []struct {
		t    target
		err  error
		want string
	}{
		{target{}, noConfigError{"p", "long words"}, "✗ pluxy is not set up on this computer yet\n"},
		{target{urlFrom: fromConfig, configFrom: fromHome}, &management.UnreachableError{URL: "http://h"}, "✗ pluxy is not running\n  Nothing answers at http://h.\n  → pluxy start  starts it in the background\n"},
		{target{urlFrom: fromConfig, configFrom: fromHome, notStarted: true}, notFoundError{"no management key"}, "✗ pluxy is not running\n  It is stopped, or has not been started yet.\n  → pluxy start  starts it in the background\n"},
		{target{}, withNextStep{notFoundError{"no account x"}, "did you mean y?"}, "✗ no account x\n  did you mean y?\n"},
	} {
		var got strings.Builder
		for _, l := range errorLines(nil, nil, c.t, c.err, 80) {
			got.WriteString(strings.TrimRight(l.plain(), " ") + "\n")
		}
		if !strings.HasPrefix(got.String(), c.want) {
			t.Errorf("%v shows\n%swant\n%s", c.err, got.String(), c.want)
		}
	}
}

func TestListsFitTheTerminal(t *testing.T) {
	now := time.Now()
	long := strings.Repeat("家のアカウント🚀", 9)
	ended := now.Add(-time.Hour)
	o := &overview{at: now}
	o.keep([]management.Account{person("a", long, "claude"), person("b", strings.Repeat("x", 90), "codex")})
	lent := []string{"a", "b"}
	views := map[string]func(int) []line{
		"accounts": func(w int) []line { return o.accountListLines(false, w) },
		"models": func(w int) []line {
			return o.modelLines(management.ModelsReply{Models: []route.ServedModel{{Model: protocol.Model{ID: strings.Repeat("model-", 20)}, Extension: "pluxy/claude", Upstream: "up", Accounts: lent}}}, w)
		},
		"keys": func(w int) []line {
			return o.keyLines([]management.ClientKey{{ID: strings.Repeat("f", 32), Label: long, Masked: "ab******cd", EndsAt: &ended, Ended: true, Accounts: &lent, Tools: []string{"codex"}}}, w)
		},
		"tools": func(w int) []line {
			return toolLines([]clientListRow{{ID: "codex", Name: "Codex", Found: true, Config: strings.Repeat("/folder", 20)}, {ID: "x", Name: long, Found: true, Connected: true, ConnectedByPluxy: true, Model: long}, {ID: "y", Name: "Away"}}, w)
		},
		"packages": func(w int) []line {
			return packageLines([]management.Package{{Installed: packages.Installed{ID: "pluxy/claude", Version: "1.0.0", Enabled: true}, Kinds: []string{"provider"}, Error: long}}, w)
		},
		"usage": func(w int) []line {
			g := usage.Group{Name: long, Provider: "pluxy/claude", Totals: usage.Totals{Requests: 1 << 40, Failure: 9, CostUSD: 12345.6, TTFTRequests: 1, AverageTTFTMS: 90000}}
			return usageLines(management.UsageReply{Enabled: true, Summary: usage.Summary{Totals: g.Totals}}, "account", []usage.Group{g}, "24h", w)
		},
		"devices": func(w int) []line {
			return o.deviceLines(management.DevicesReply{Devices: []management.Device{{ID: "d", Name: long, LimitedTo: &lent, MissingProviders: []string{"pluxy/claude"}}},
				Requests: []management.LinkRequest{{Name: long, Match: "one-two-three"}}, Accounts: []management.LentAccount{{ID: "a", Why: long}}}, w)
		},
	}
	for name, view := range views {
		for width := 40; width <= 140; width++ {
			for _, l := range view(width) {
				if l.width() > width {
					t.Fatalf("%s at %d columns: a line takes %d: %q", name, width, l.width(), l.plain())
				}
			}
		}
	}
}

func TestProseWrapsAtWords(t *testing.T) {
	for _, c := range []struct{ said, want string }{
		{"short\n", "short\n"},
		{"one two three four five six\n", "one two three four\nfive six\n"},
		{"  --as    long words that go on here\n", "  --as    long words\n          that go on\n          here\n"},
		{"it stopped: pluxy start --as process\n", "it stopped:\npluxy start --as process\n"},
		{"/a/path/that/is/longer/than/the/line\n", "/a/path/that/is/longer/than/the/line\n"},
	} {
		if got := wrapProse(c.said, 20); got != c.want {
			t.Errorf("%q wraps to %q, want %q", c.said, got, c.want)
		}
	}
}

func TestPluralsNameTheirGroup(t *testing.T) {
	for said, want := range map[string]string{"accounts": "account list", "accounts --json": "account list", "accounts show x": "account show", "models": "model list", "keys add": "key add", "computers": "device list", "devices add": "device add", "extensions": "ext list", "sessions": "session pins"} {
		cmd, _ := find(strings.Fields(said))
		if cmd == nil || cmd.words != want {
			t.Errorf("pluxy %s runs %v, want %s", said, cmd, want)
		}
	}
	for word := range groupNames {
		if !isBuiltinWord(word) {
			t.Errorf("an extension could take the word %q", word)
		}
	}
}
