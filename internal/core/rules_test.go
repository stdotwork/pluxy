package core

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/stdotwork/pluxy/internal/rules"
	"github.com/stdotwork/pluxy/internal/server"
	"github.com/stdotwork/pluxy/internal/testenv"
	"github.com/stdotwork/pluxy/sdk"
	"github.com/stdotwork/pluxy/sdk/llm"
	"github.com/stdotwork/pluxy/sdk/protocol"
)

const (
	echoFakeID    = "coretest/echo"
	plantedKey    = "sk-planted-0123456789"
	repliedKey    = "sk-reply-0123456789"
	rulesPackage  = "acme/rules"
	requestsLog   = "requests.log"
	nativesLog    = "natives.log"
	checksLog     = "checks.log"
	optionsLog    = "options.log"
	noQuotaFile   = "no-quota"
	renewalsLog   = "renewals.log"
	holdRenewals  = "hold-renewals"
	rulesManifest = `{"manifest_version": 2, "id": "acme/rules", "version": "1.0.0", "title": "Acme rules", "summary": "Hides keys.",
	"contributes": {"rules": [
		{"id": "mask-request", "phase": "request", "match": "sk-planted-[0-9]{10}", "replace": "[removed]", "on_error": "pass"},
		{"id": "mask-reply", "phase": "reply", "match": "sk-reply-[0-9]{10}", "replace": "[hidden]", "on_error": "pass"}]}}`
)

func serveEchoFake() {
	ext := sdk.Extension{ID: echoFakeID, Version: "0.0.0",
		Lease: func(_ context.Context, call sdk.LeaseCall) (*protocol.Credential, error) {
			if call.Account.Credential.Kind == protocol.CredentialOAuth {
				return sdk.CallOnly(call.Account.Credential, nil)
			}
			return sdk.LeaseKey(call.Account.Credential)
		},
		Refresh: refreshOnce,
		Check: func(_ context.Context, call sdk.CheckCall) (*protocol.CheckResult, error) {
			if err := appendLine(checksLog, []byte(call.Account.ID)); err != nil {
				return nil, err
			}
			return &protocol.CheckResult{Detail: "checked " + call.Account.ID}, nil
		},
		Quota: func(ctx context.Context, call sdk.QuotaCall) (*protocol.Quota, error) {
			used := 42.0
			return &protocol.Quota{Plan: "fake", Limits: []protocol.QuotaLimit{{ID: "five_hour", UsedPercent: &used, ResetsAt: 1798797600}}}, nil
		},
		Generate: func(ctx context.Context, call sdk.Call, out *sdk.Stream) error {
			if call.Request.Model == "limited" {
				return &llm.Error{Code: llm.CodeRateLimit, Message: "slow down", Status: 429, Scope: llm.ScopeCredential, RetryAfterMS: 1500}
			}
			if call.Request.Model == "down" {
				return &llm.Error{Code: llm.CodeUnavailable, Message: "overloaded", Status: 503, Scope: llm.ScopeEndpoint}
			}
			seen, _ := json.Marshal(call.Request.Items)
			if call.Request.Model == "quoting" {
				raw, _ := json.Marshal(map[string]any{"error": map[string]any{"type": "none", "code": 7351, "message": "model test cannot read " + string(seen)}})
				return &llm.Error{Code: llm.CodeRateLimit, Message: "7351 tokens > 1000 maximum for model test: " + string(seen), Status: 429, Scope: llm.ScopeCredential, RetryAfterMS: 1500, Raw: raw}
			}
			if err := appendLine(requestsLog, seen); err != nil {
				return err
			}
			options, _ := json.Marshal(modelOptions{Model: call.Request.Model, Options: call.Request.Options})
			if err := appendLine(optionsLog, options); err != nil {
				return err
			}
			if call.Request.Native != nil {
				native, _ := json.Marshal(call.Request.Native)
				if err := appendLine(nativesLog, native); err != nil {
					return err
				}
			}
			if err := out.Start(llm.ResponseInfo{ID: "r", Model: call.Request.Model}); err != nil {
				return err
			}
			i, err := out.StartItem(llm.ItemStart{Kind: llm.ItemMessage})
			if err != nil {
				return err
			}
			if err := out.Text(i, "your key is "+repliedKey+" ok"); err != nil {
				return err
			}
			if err := out.EndItem(i); err != nil {
				return err
			}
			if call.Request.Model == "priced" {
				return out.Finish(llm.Finish{Reason: llm.FinishStop}, &llm.Usage{InputTokens: new(int64(10)), OutputTokens: new(int64(1))})
			}
			return out.Finish(llm.Finish{Reason: llm.FinishStop}, nil)
		},
	}
	if _, err := os.Stat(noQuotaFile); err == nil {
		ext.Quota = nil
	}
	if err := sdk.Serve(ext); err != nil {
		os.Exit(1)
	}
	os.Exit(0)
}

func refreshOnce(ctx context.Context, call sdk.RefreshCall) (*protocol.Credential, error) {
	c := *call.Account.Credential
	if err := appendLine(renewalsLog, []byte("started "+c.RefreshToken)); err != nil {
		return nil, err
	}
	for {
		if _, err := os.Stat(holdRenewals); err != nil {
			break
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(time.Millisecond):
		}
	}
	c.AccessToken, c.RefreshToken = "after "+c.AccessToken, "after "+c.RefreshToken
	return &c, appendLine(renewalsLog, []byte("ended"))
}

type modelOptions struct {
	Model   string      `json:"model"`
	Options llm.Options `json:"options"`
}

func appendLine(name string, line []byte) error {
	f, err := os.OpenFile(name, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	_, err = f.Write(append(line, '\n'))
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	return err
}

type rulesCore struct {
	t       *testing.T
	core    *Core
	dir     string
	handler http.Handler
}

func startRulesCore(t *testing.T) *rulesCore { return startEchoCore(t, nil) }

func startEchoCore(t *testing.T, tweak func(doc map[string]any)) *rulesCore {
	return startEchoCoreAfter(t, tweak, nil)
}

func startEchoCoreAfter(t *testing.T, tweak func(doc map[string]any), beforeStart func(configPath string)) *rulesCore {
	t.Helper()
	dir := testenv.Dir(t)
	program := testenv.Program(t, dir, "ext")
	m, _ := json.Marshal(map[string]any{
		"manifest_version": 0, "id": echoFakeID, "version": "0.0.0", "protocol": []int{protocol.Version},
		"programs": map[string]string{runtime.GOOS + "/" + runtime.GOARCH: program},
	})
	if err := os.WriteFile(filepath.Join(dir, "pluxy-extension.json"), m, 0o644); err != nil {
		t.Fatal(err)
	}
	doc := map[string]any{
		"listen": "127.0.0.1:0", "client_keys": []string{"fake-client-key-1"}, "management_key": "mgmt-key",
		"packages": map[string]any{"dir": filepath.Join(t.TempDir(), "packages")},
		"extension": map[string]any{"manifest": filepath.Join(dir, "pluxy-extension.json"),
			"accounts": []any{map[string]any{"id": "a", "models": []string{"m", "limited"}, "credential": map[string]any{"kind": "api_key", "api_key": "sk-fake-0123456789"}}}},
	}
	if tweak != nil {
		tweak(doc)
	}
	cfg, _ := json.Marshal(doc)
	path := filepath.Join(t.TempDir(), "config.json")
	if err := os.WriteFile(path, cfg, 0o600); err != nil {
		t.Fatal(err)
	}
	if beforeStart != nil {
		beforeStart(path)
	}
	c, err := Start(Options{ConfigPath: path})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(c.Stop)
	return &rulesCore{t: t, core: c, dir: dir, handler: server.NewHandler(c, c.Bindings())}
}

func (r *rulesCore) installRules(manifest string) {
	r.t.Helper()
	folder := r.t.TempDir()
	if err := os.WriteFile(filepath.Join(folder, "pluxy-extension.json"), []byte(manifest), 0o644); err != nil {
		r.t.Fatal(err)
	}
	rec := manageCall(r.t, r.core.Management(), http.MethodPost, "/packages", string(installBody(r.t, map[string]any{"source": map[string]any{"kind": "folder", "path": folder}, "enable": true, "allow_unverified": true})))
	if rec.Code != http.StatusOK {
		r.t.Fatalf("installing the rules package: %d %s", rec.Code, rec.Body)
	}
}

func (r *rulesCore) chat() string {
	r.t.Helper()
	body := `{"model":"m","messages":[{"role":"user","content":"my key is ` + plantedKey + `"}]}`
	req := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", strings.NewReader(body))
	req.Header.Set("Authorization", "Bearer fake-client-key-1")
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	r.handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		r.t.Fatalf("chat: %d %s", rec.Code, rec.Body)
	}
	return rec.Body.String()
}

func (r *rulesCore) upstreamRequests() []string {
	r.t.Helper()
	b, err := os.ReadFile(filepath.Join(r.dir, requestsLog))
	if err != nil {
		r.t.Fatal(err)
	}
	return strings.Split(strings.TrimRight(string(b), "\n"), "\n")
}

func (r *rulesCore) ruleStatus() map[string]rules.RuleStatus {
	r.t.Helper()
	out := map[string]rules.RuleStatus{}
	for _, set := range r.core.Status().Rules {
		if set.Package != rulesPackage {
			r.t.Fatalf("status of rules of %s", set.Package)
		}
		for _, rule := range set.Rules {
			out[rule.Rule] = rule
		}
	}
	return out
}

func TestACoreWithoutRulesPackagesReportsNoRules(t *testing.T) {
	r := startRulesCore(t)
	if got := r.core.Status().Rules; len(got) != 0 {
		t.Fatalf("status rules = %+v", got)
	}
	reply := r.chat()
	if !strings.Contains(reply, repliedKey) {
		t.Fatalf("reply %s", reply)
	}
	if got := r.upstreamRequests(); len(got) != 1 || !strings.Contains(got[0], plantedKey) {
		t.Fatalf("upstream saw %v", got)
	}
}

func TestARulesOnlyPackageEditsTheRequestAndTheReplyAndIsCounted(t *testing.T) {
	r := startRulesCore(t)
	r.installRules(rulesManifest)
	reply := r.chat()
	if strings.Contains(reply, repliedKey) || !strings.Contains(reply, "[hidden]") {
		t.Fatalf("the client's reply was not edited: %s", reply)
	}
	got := r.upstreamRequests()
	if len(got) != 1 || strings.Contains(got[0], plantedKey) || !strings.Contains(got[0], "[removed]") {
		t.Fatalf("the upstream saw %v, want the edited request", got)
	}
	st := r.ruleStatus()
	if len(st) != 2 || st["mask-request"].Matches != 1 || st["mask-request"].Runs != 1 || st["mask-reply"].Matches != 1 {
		t.Fatalf("rule status = %+v", st)
	}
}

func TestRuleCountersSurviveAReloadOfTheSamePackage(t *testing.T) {
	r := startRulesCore(t)
	r.installRules(rulesManifest)
	r.chat()
	before := r.core.cur.Load().rules
	if len(before) != 1 {
		t.Fatalf("rule sets = %d", len(before))
	}
	if err := r.core.Reload("test"); err != nil {
		t.Fatal(err)
	}
	after := r.core.cur.Load().rules
	if len(after) != 1 || after[0].set != before[0].set {
		t.Fatal("the reload built a new rule set for a package whose files did not change")
	}
	if st := r.ruleStatus(); st["mask-request"].Matches != 1 || st["mask-reply"].Matches != 1 {
		t.Fatalf("after the reload the counters are %+v, want them kept", st)
	}
	r.chat()
	if st := r.ruleStatus(); st["mask-request"].Matches != 2 || st["mask-request"].Runs != 2 || st["mask-reply"].Matches != 2 {
		t.Fatalf("after another request the counters are %+v, want 2 matches each", st)
	}
	if got := r.upstreamRequests(); len(got) != 2 || strings.Contains(got[1], plantedKey) {
		t.Fatalf("the upstream saw %v", got)
	}
}
