package e2e

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/stdotwork/pluxy/next/internal/testenv"
)

type listedAccount struct {
	ID             string `json:"id"`
	Extension      string `json:"extension"`
	Source         string `json:"source"`
	ActiveRequests int    `json:"active_requests"`
	Health         struct {
		State string `json:"state"`
	} `json:"health"`
}

func TestPanelcoreDemo(t *testing.T) {
	t.Parallel()
	bin := filepath.Join(t.TempDir(), testenv.Exe("panelcore"))
	build := exec.Command("go", "build", "-buildvcs=false", "-o", bin, "./panelcore")
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("go build ./panelcore: %v\n%s", err, out)
	}
	home := t.TempDir()
	tailscaleOnPath := t.TempDir()
	fakeTailscale, err := os.ReadFile(filepath.Join(binDir, testenv.Exe("testtailscale")))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(tailscaleOnPath, testenv.Exe("tailscale")), fakeTailscale, 0o755); err != nil {
		t.Fatal(err)
	}
	env := slices.DeleteFunc(append(os.Environ(), testHomeEnv(home)...), func(kv string) bool {
		return strings.HasPrefix(kv, "PLUXY_TAILSCALE=") || strings.HasPrefix(kv, "PATH=")
	})
	env = append(env, "PATH="+tailscaleOnPath+string(os.PathListSeparator)+os.Getenv("PATH"))
	prepare := exec.Command(bin, "-prepare", t.TempDir())
	prepare.Env = env
	if out, err := prepare.CombinedOutput(); err != nil {
		t.Fatalf("panelcore -prepare: %v\n%s", err, out)
	}
	ctx, cancel := context.WithCancel(context.Background())
	var (
		cmd     *exec.Cmd
		stdin   io.WriteCloser
		stderr  *bytes.Buffer
		lines   chan string
		listen  string
		line    string
		stopped bool
	)
	t.Cleanup(func() {
		cancel()
		if t.Failed() {
			t.Logf("panelcore's stderr:\n%s", stderr.String())
		}
	})
	for attempt := 1; ; attempt++ {
		ln, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		listen = ln.Addr().String()
		ln.Close()

		cmd = exec.CommandContext(ctx, bin, "-demo", "-listen", listen)
		cmd.Env = env
		testenv.Interruptible(cmd)
		cmd.Cancel = func() error { return testenv.Interrupt(cmd.Process) }
		cmd.WaitDelay = 15 * time.Second
		if stdin, err = cmd.StdinPipe(); err != nil {
			t.Fatal(err)
		}
		stdout, err := cmd.StdoutPipe()
		if err != nil {
			t.Fatal(err)
		}
		stderr = &bytes.Buffer{}
		cmd.Stderr = stderr
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		lines = make(chan string, 1)
		go func() {
			sc := bufio.NewScanner(stdout)
			for sc.Scan() {
				lines <- sc.Text()
			}
			close(lines)
		}()
		select {
		case line = <-lines:
		case <-time.After(3 * time.Minute):
			stdin.Close()
			_ = cmd.Wait()
			t.Fatal("panelcore -demo printed no line within 3 minutes")
		}
		if line != "" || attempt == 5 {
			break
		}
		_ = cmd.Wait()
		if !strings.Contains(stderr.String(), "address already in use") {
			break
		}
		t.Logf("attempt %d: %s was taken between the free-port probe and panelcore's bind; trying another", attempt, listen)
	}
	t.Cleanup(func() {
		if !stopped {
			stdin.Close()
			_ = cmd.Wait()
		}
	})
	var ready map[string]string
	if err := json.Unmarshal([]byte(line), &ready); err != nil {
		t.Fatalf("panelcore's first line is not JSON: %v: %s", err, line)
	}
	for _, k := range []string{"base", "key", "client_key", "config"} {
		if ready[k] == "" {
			t.Errorf("panelcore's line has no %q: %s", k, line)
		}
	}
	if len(ready) != 4 {
		t.Errorf("panelcore's line has %d members, want the 4 it prints without -demo: %s", len(ready), line)
	}
	if want := "http://" + listen; ready["base"] != want {
		t.Errorf("base = %q, want %q (-listen)", ready["base"], want)
	}
	base, key := ready["base"], ready["key"]
	get := func(path string, out any) {
		t.Helper()
		code, raw := managedJSON(t, base, key, http.MethodGet, path, nil)
		if code != http.StatusOK {
			t.Fatalf("GET %s: %d: %s", path, code, raw)
		}
		if err := json.Unmarshal(raw, out); err != nil {
			t.Fatalf("GET %s: %v: %s", path, err, raw)
		}
	}

	var network struct {
		Methods []struct {
			ID    string `json:"id"`
			State string `json:"state"`
		} `json:"methods"`
	}
	get("/network", &network)
	for _, m := range network.Methods {
		if m.ID == "tailscale" && m.State != "not_installed" {
			t.Errorf("panelcore's core reads the tailscale program on PATH (state %s); its tests must never reach a real Tailscale", m.State)
		}
	}

	var accounts struct {
		Accounts []listedAccount `json:"accounts"`
	}
	get("/accounts", &accounts)
	if n := len(accounts.Accounts); n < 8 || n > 12 {
		t.Errorf("%d accounts, want 8 to 12", n)
	}
	states, providers, longest := map[string][]string{}, map[string]bool{}, ""
	for _, a := range accounts.Accounts {
		states[a.Health.State] = append(states[a.Health.State], a.ID)
		providers[a.Extension] = true
		if len(a.ID) > len(longest) {
			longest = a.ID
		}
	}
	for _, state := range []string{"ok", "cooling", "exhausted", "needs_login", "banned", "disabled"} {
		if len(states[state]) == 0 {
			t.Errorf("no account is %s; states: %v", state, states)
		}
	}
	if len(providers) < 3 {
		t.Errorf("accounts of %d providers, want at least 3: %v", len(providers), providers)
	}
	if len(longest) < 60 {
		t.Errorf("the longest account ID is %q, want one of 60 characters or more", longest)
	}
	sources := map[string]bool{}
	for _, a := range accounts.Accounts {
		sources[a.Source] = true
	}
	if !sources["config"] || !sources["login"] {
		t.Errorf("account sources %v, want config and login", sources)
	}

	var quota struct {
		Quota struct {
			Limits []struct {
				ID          string  `json:"id"`
				UsedPercent float64 `json:"used_percent"`
			} `json:"limits"`
		} `json:"quota"`
	}
	get("/accounts/aurora-pro/quota", &quota)
	if l := quota.Quota.Limits; len(l) != 2 || l[0].UsedPercent < 90 {
		t.Errorf("aurora-pro quota %+v, want two windows with the five-hour one near its limit", l)
	}
	get("/accounts/borealis-main/quota", &quota)
	if len(quota.Quota.Limits) != 0 {
		t.Errorf("borealis-main quota %+v, want no windows", quota.Quota.Limits)
	}

	var keys struct {
		Keys []struct{ ID string } `json:"keys"`
	}
	get("/client-keys", &keys)
	if len(keys.Keys) != 3 {
		t.Errorf("%d client keys, want 3", len(keys.Keys))
	}
	var chains struct {
		Chains []struct {
			Name  string            `json:"name"`
			Steps []json.RawMessage `json:"steps"`
		} `json:"chains"`
	}
	get("/chains", &chains)
	if len(chains.Chains) != 1 || len(chains.Chains[0].Steps) < 2 {
		t.Errorf("chains %+v, want one with a fallback step", chains.Chains)
	}

	var sum usageSummary
	get("/usage?since=30d&bucket=24h", &sum)
	if sum.Requests < 300 || sum.Failure == 0 || sum.Tokens.Total == 0 {
		t.Errorf("usage: %d requests, %d failed, %d tokens; want 300 or more requests, some failed, tokens", sum.Requests, sum.Failure, sum.Tokens.Total)
	}
	withTokens, long := 0, false
	for _, m := range sum.Models {
		if m.Tokens.Total > 0 {
			withTokens++
		}
		long = long || len(m.Name) > 60
	}
	if withTokens < 5 || !long {
		t.Errorf("%d models with tokens, a long model name: %v; want at least 5 and true (%+v)", withTokens, long, sum.Models)
	}
	if len(sum.Keys) != 3 || len(sum.Providers) < 3 {
		t.Errorf("usage by key %d, by provider %d; want 3 and at least 3", len(sum.Keys), len(sum.Providers))
	}
	days := 0
	for _, b := range sum.Series {
		if b.Requests > 0 {
			days++
		}
	}
	if days < 7 {
		t.Errorf("requests on %d days, want at least 7", days)
	}
	for _, g := range sum.Accounts {
		if !slices.ContainsFunc(accounts.Accounts, func(a listedAccount) bool { return a.ID == g.Name }) {
			t.Errorf("usage names the account %q, which is not listed", g.Name)
		}
	}

	var events struct {
		Events []struct {
			ID       string `json:"id"`
			Failed   bool   `json:"failed"`
			Attempts int    `json:"attempts"`
		} `json:"events"`
	}
	get("/usage/events?before=0&limit=1000", &events)
	var fellBack, failedWithLog int
	for _, e := range events.Events {
		if e.Attempts > 1 && !e.Failed {
			fellBack++
		}
		if e.Failed && e.ID != "" {
			code, raw := managedJSON(t, base, key, http.MethodGet, "/request-log-by-id/"+e.ID, nil)
			if code != http.StatusOK || !strings.Contains(string(raw), e.ID) {
				t.Errorf("request log of failed request %s: %d: %.200s", e.ID, code, raw)
				break
			}
			failedWithLog++
		}
	}
	if fellBack == 0 || failedWithLog == 0 {
		t.Errorf("%d requests fell back, %d failed requests have a log; want some of both (of %d events)", fellBack, failedWithLog, len(events.Events))
	}

	sampleActive := func() (withActive, total int, counts map[string]int) {
		var cur struct {
			Accounts []listedAccount `json:"accounts"`
		}
		get("/accounts", &cur)
		counts = map[string]int{}
		for _, a := range cur.Accounts {
			if a.ActiveRequests > 0 {
				withActive++
				total += a.ActiveRequests
				counts[a.ID] = a.ActiveRequests
			}
		}
		return withActive, total, counts
	}
	deadline := time.Now().Add(5 * time.Second)
	var withActive, total int
	var counts map[string]int
	for {
		withActive, total, counts = sampleActive()
		if withActive >= 2 && total > 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("after 5s, %d accounts have active requests (total %d, counts %v); want at least 2 accounts", withActive, total, counts)
		}
		time.Sleep(200 * time.Millisecond)
	}
	for i := range 3 {
		time.Sleep(time.Second)
		withActive, total, counts = sampleActive()
		if withActive < 2 || total == 0 {
			t.Errorf("sample %d: %d accounts have active requests (total %d, counts %v); want at least 2 accounts and total > 0", i+1, withActive, total, counts)
		}
	}

	if code, raw := managedJSON(t, base, key, http.MethodPost, "/setup/clients/claude-code/connect", nil); code != http.StatusOK {
		t.Errorf("connect claude-code: %d: %s", code, raw)
	}
	if _, err := os.Lstat(filepath.Join(home, ".claude")); !os.IsNotExist(err) {
		t.Errorf("connect wrote in the home of panelcore's caller: ~/.claude: %v", err)
	}
	ownSettings := filepath.Join(filepath.Dir(ready["config"]), "home", ".claude", "settings.json")
	if b, err := os.ReadFile(ownSettings); err != nil || !strings.Contains(string(b), base) {
		t.Errorf("Claude Code's settings in panelcore's home folder: %v: %s", err, b)
	}

	stopAt := time.Now()
	stdin.Close()
	err = cmd.Wait()
	stopped = true
	if err != nil {
		t.Errorf("panelcore -demo exited with error on stdin close: %v", err)
	}
	if took := time.Since(stopAt); took > 5*time.Second {
		t.Errorf("panelcore -demo took %s to stop after stdin close, want <= 5s", took)
	}
}
