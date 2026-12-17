package e2e

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stdotwork/pluxy/next/internal/routers"
	"github.com/stdotwork/pluxy/next/internal/testenv"
	mgmt "github.com/stdotwork/pluxy/next/management"
)

const (
	autoPackage   = "pluxy/example-auto"
	weeklyPackage = "pluxy/example-weekly-pacing"
	weeklyName    = weeklyPackage + "/weekly"
	slowPackage   = "pluxy-test/router"
	slowName      = slowPackage + "/slow"
)

var routerBuild struct {
	once sync.Once
	err  error
}

func buildRouterPackages() error {
	for _, p := range []struct{ dir, program, src string }{
		{"example-auto", "auto", "../examples/auto"},
		{"example-weekly-pacing", "weekly-pacing", "../examples/weekly-pacing"},
		{"testrouter", "testrouter", "./testrouter"},
	} {
		program := testenv.Exe(p.program)
		out := filepath.Join(binDir, p.dir)
		cmd := exec.Command("go", "build", "-buildvcs=false", "-o", filepath.Join(out, program), p.src)
		cmd.Stdout, cmd.Stderr = os.Stderr, os.Stderr
		if err := cmd.Run(); err != nil {
			return fmt.Errorf("building %s: %w", p.src, err)
		}
		raw, err := os.ReadFile(filepath.Join(p.src, "pluxy-extension.json"))
		if err != nil {
			return err
		}
		var manifest map[string]any
		if err := json.Unmarshal(raw, &manifest); err != nil {
			return err
		}
		manifest["programs"] = map[string]string{runtime.GOOS + "/" + runtime.GOARCH: program}
		raw, _ = json.Marshal(manifest)
		if err := os.WriteFile(filepath.Join(out, "pluxy-extension.json"), raw, 0o644); err != nil {
			return err
		}
	}
	return nil
}

type routerAccount struct {
	id, key string
	models  []string
}

type routerRig struct {
	t       *testing.T
	base    string
	cfgPath string
	logs    *coreLog
	argv    []string
	up      *hookUpstream
	env     []string
	stop    func()
}

func startRouterRig(t *testing.T, routing map[string]any, accounts ...routerAccount) *routerRig {
	t.Helper()
	routerBuild.once.Do(func() { routerBuild.err = buildRouterPackages() })
	if routerBuild.err != nil {
		t.Fatal(routerBuild.err)
	}
	u := newHookUpstream(t)
	var list []any
	for _, a := range accounts {
		list = append(list, map[string]any{
			"id": a.id, "models": a.models,
			"settings":   map[string]any{"base_url": u.URL + "/v1"},
			"credential": map[string]any{"kind": "api_key", "api_key": a.key},
		})
	}
	dir := t.TempDir()
	config := hookConfig(dir, map[string]any{"manifest": filepath.Join(binDir, "pluxy-extension.json"), "accounts": list})
	if routing != nil {
		config["routing"] = routing
	}
	cfg, _ := json.Marshal(config)
	r := &routerRig{t: t, cfgPath: filepath.Join(dir, "config.json"), up: u}
	if err := os.WriteFile(r.cfgPath, cfg, 0o600); err != nil {
		t.Fatal(err)
	}
	r.argv = append([]string{"-config", r.cfgPath}, noWatch...)
	r.start()
	return r
}

func (r *routerRig) start() {
	r.t.Helper()
	base, logs, stop, err := startCoreStoppable(r.t, filepath.Join(binDir, "pluxy"), r.argv...)
	if err != nil {
		r.t.Fatal(err)
	}
	r.base, r.logs, r.stop = base, logs, stop
	r.env = []string{"PLUXY_URL=" + base, "PLUXY_MANAGEMENT_KEY=" + managementKey}
}

func (r *routerRig) install(folder, id string) {
	r.t.Helper()
	cliEnv := append([]string{"HOME=" + r.t.TempDir(), "PATH=" + os.Getenv("PATH")}, r.env...)
	res := runCLIInAgreeing(r.t, binDir, cliEnv, "ext", "install", "./"+folder)
	if res.code != 0 || !strings.Contains(res.stdout, id+" ") || !strings.Contains(res.stdout, "active") {
		r.t.Fatalf("installing %s: %s", id, res)
	}
	deadline := time.Now().Add(15 * time.Second)
	for r.routerPackage(id) == nil {
		if time.Now().After(deadline) {
			r.t.Fatalf("GET /status lists no routers of %s", id)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func (r *routerRig) configure(id string, values map[string]any) {
	r.t.Helper()
	var reply map[string]any
	if code := manage(r.t, r.base, "PATCH", "/extensions/"+id+"/config", map[string]any{"values": values}, &reply); code != http.StatusOK {
		r.t.Fatalf("PATCH settings of %s %v: status %d %v", id, values, code, reply)
	}
	r.stop()
	r.start()
}

func (r *routerRig) status() mgmt.Status {
	r.t.Helper()
	var st mgmt.Status
	if code := manage(r.t, r.base, "GET", "/status", nil, &st); code != http.StatusOK {
		r.t.Fatalf("GET /status: %d", code)
	}
	return st
}

func (r *routerRig) routerPackage(id string) *routers.PackageStatus {
	r.t.Helper()
	for _, p := range r.status().Routers {
		if p.Package == id {
			return &p
		}
	}
	return nil
}

func (r *routerRig) router(pkg, id string) routers.RouterStatus {
	r.t.Helper()
	p := r.routerPackage(pkg)
	if p == nil {
		r.t.Fatalf("GET /status lists no routers of %s", pkg)
	}
	for _, s := range p.Routers {
		if s.Router == id {
			return s
		}
	}
	r.t.Fatalf("GET /status lists no router %s of %s: %+v", id, pkg, p.Routers)
	return routers.RouterStatus{}
}

type routerReply struct {
	status  int
	header  http.Header
	body    string
	took    time.Duration
	model   string
	account string
}

func (r *routerRig) ask(model, prompt string, headers ...string) routerReply {
	r.t.Helper()
	body, _ := json.Marshal(map[string]any{"model": model, "messages": []map[string]string{{"role": "user", "content": prompt}}})
	req, err := http.NewRequest(http.MethodPost, r.base+"/v1/chat/completions", strings.NewReader(string(body)))
	if err != nil {
		r.t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+clientKey)
	for i := 0; i+1 < len(headers); i += 2 {
		req.Header.Set(headers[i], headers[i+1])
	}
	start := time.Now()
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		r.t.Fatal(err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	return routerReply{status: resp.StatusCode, header: resp.Header, body: string(raw), took: time.Since(start),
		model: resp.Header.Get("X-Pluxy-Model"), account: resp.Header.Get("X-Pluxy-Account")}
}

func (r *routerRig) mustAsk(model, prompt string, headers ...string) routerReply {
	r.t.Helper()
	got := r.ask(model, prompt, headers...)
	if got.status != http.StatusOK || !strings.Contains(got.body, "Done.") {
		r.t.Fatalf("request for %s %q: %d %s", model, prompt, got.status, got.body)
	}
	return got
}

func (r *routerRig) upstreamModels() []string {
	var out []string
	for _, q := range r.up.requests() {
		var b struct {
			Model string `json:"model"`
		}
		_ = json.Unmarshal([]byte(q.body), &b)
		out = append(out, b.Model)
	}
	return out
}

func (r *routerRig) upstreamKeys() []string {
	var out []string
	for _, q := range r.up.requests() {
		out = append(out, strings.TrimPrefix(q.auth, "Bearer "))
	}
	return out
}

func autoAccounts() []routerAccount {
	return []routerAccount{
		{id: "acct-strong", key: "key-strong", models: []string{"strong-m"}},
		{id: "acct-fast", key: "key-fast", models: []string{"fast-m"}},
	}
}

func pooledAccounts() []routerAccount {
	return []routerAccount{
		{id: "acct-a", key: "key-a", models: []string{"gpt-test"}},
		{id: "acct-b", key: "key-b", models: []string{"gpt-test"}},
	}
}

func TestRoutersVirtualModelAutoPicksTheModelPerPrompt(t *testing.T) {
	t.Parallel()
	r := startRouterRig(t, nil, autoAccounts()...)
	r.install("example-auto", autoPackage)
	r.configure(autoPackage, map[string]any{"strong": "strong-m", "fast": "fast-m", "long_prompt": 500})

	var listed struct {
		Data []struct {
			ID   string `json:"id"`
			From string `json:"from"`
		} `json:"data"`
	}
	req, _ := http.NewRequest(http.MethodGet, r.base+"/v1/models", nil)
	req.Header.Set("Authorization", "Bearer "+clientKey)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if err := json.Unmarshal(raw, &listed); err != nil {
		t.Fatalf("GET /v1/models: %v: %s", err, raw)
	}
	var ids []string
	autoFrom := ""
	for _, m := range listed.Data {
		ids = append(ids, m.ID)
		if m.ID == "auto" {
			autoFrom = m.From
		}
	}
	if !slices.Contains(ids, "auto") || !slices.Contains(ids, "strong-m") || !slices.Contains(ids, "fast-m") {
		t.Fatalf("GET /v1/models lists %v, want auto, strong-m and fast-m", ids)
	}
	if autoFrom != "virtual" {
		t.Errorf("GET /v1/models: auto is from %q, want virtual: %s", autoFrom, raw)
	}

	var managed struct {
		Models []struct {
			ID        string   `json:"id"`
			Virtual   bool     `json:"virtual"`
			Extension string   `json:"extension"`
			Accounts  []string `json:"accounts"`
		} `json:"models"`
	}
	if code := manage(t, r.base, "GET", "/models", nil, &managed); code != http.StatusOK {
		t.Fatalf("GET /models: %d", code)
	}
	found := false
	for _, m := range managed.Models {
		if m.ID == "auto" {
			found = true
			if !m.Virtual || m.Extension != autoPackage || len(m.Accounts) != 0 {
				t.Errorf("GET /models auto = %+v, want virtual, from %s, with no accounts", m, autoPackage)
			}
		} else if m.Virtual {
			t.Errorf("GET /models marks %s virtual", m.ID)
		}
	}
	if !found {
		t.Fatalf("GET /models lists no auto: %+v", managed.Models)
	}

	short := r.mustAsk("auto", "hello there")
	if short.model != "fast-m" {
		t.Errorf("a short prompt went to %q, want fast-m", short.model)
	}
	heavy := r.mustAsk("auto", "please refactor the parser")
	if heavy.model != "strong-m" {
		t.Errorf("a prompt about refactoring went to %q, want strong-m", heavy.model)
	}
	long := r.mustAsk("auto", strings.Repeat("word ", 150))
	if long.model != "strong-m" {
		t.Errorf("a prompt over long_prompt went to %q, want strong-m", long.model)
	}
	if got, want := r.upstreamModels(), []string{"fast-m", "strong-m", "strong-m"}; !slices.Equal(got, want) {
		t.Errorf("the upstream got models %v, want %v", got, want)
	}
	if got, want := r.upstreamKeys(), []string{"key-fast", "key-strong", "key-strong"}; !slices.Equal(got, want) {
		t.Errorf("the upstream got keys %v, want %v", got, want)
	}

	st := r.router(autoPackage, "auto")
	if st.Kind != "model" || st.Calls != 3 || st.Decided != 3 || st.Errors != 0 || st.Timeouts != 0 || !st.InUse || !st.ReadsPrompt || st.Breaker != "closed" {
		t.Errorf("GET /status auto: %+v", st)
	}
}

func TestRoutersVirtualModelStaysOnTheModelWithinASession(t *testing.T) {
	t.Parallel()
	for name, routing := range map[string]map[string]any{
		"with session affinity":    nil,
		"without session affinity": {"session_affinity": map[string]any{"enabled": false}},
	} {
		t.Run(name, func(t *testing.T) {
			r := startRouterRig(t, routing, autoAccounts()...)
			r.install("example-auto", autoPackage)
			r.configure(autoPackage, map[string]any{"strong": "strong-m", "fast": "fast-m"})

			first := r.mustAsk("auto", "please design the cache", "X-Session-Id", "conversation-1")
			if first.model != "strong-m" || first.account == "" {
				t.Fatalf("the first request of the conversation: model %q account %q, want strong-m", first.model, first.account)
			}
			second := r.mustAsk("auto", "thanks", "X-Session-Id", "conversation-1")
			if second.model != first.model || second.account != first.account {
				t.Errorf("the second request of the conversation went to %s on %s, want %s on %s", second.model, second.account, first.model, first.account)
			}

			other := r.mustAsk("auto", "thanks", "X-Session-Id", "conversation-2")
			if other.model != "fast-m" {
				t.Errorf("a short prompt in another conversation went to %q, want fast-m", other.model)
			}
			bare := r.mustAsk("auto", "thanks")
			if bare.model != "fast-m" {
				t.Errorf("a short prompt with no session went to %q, want fast-m", bare.model)
			}
			if got, want := r.upstreamModels(), []string{"strong-m", "strong-m", "fast-m", "fast-m"}; !slices.Equal(got, want) {
				t.Errorf("the upstream got models %v, want %v", got, want)
			}
			if st := r.router(autoPackage, "auto"); st.Calls != 4 || st.Decided != 4 {
				t.Errorf("GET /status auto: %+v, want 4 calls", st)
			}
		})
	}
}

func TestRoutersVirtualModelFailsWhenItsProgramIsNotRunning(t *testing.T) {
	t.Parallel()
	r := startRouterRig(t, nil, autoAccounts()...)
	r.install("example-auto", autoPackage)
	r.configure(autoPackage, map[string]any{"strong": "strong-m", "fast": "fast-m"})
	r.mustAsk("auto", "hello")
	r.stop()

	program := filepath.Join(filepath.Dir(r.cfgPath), "packages", "pluxy", "example-auto", "0.1.0", testenv.Exe("auto"))
	if err := os.Remove(program); err != nil {
		t.Fatalf("the installed program is not where the test expects it: %v", err)
	}
	served := len(r.up.requests())
	r.start()

	got := r.ask("auto", "hello")
	if got.status != http.StatusServiceUnavailable {
		t.Fatalf("a request for auto whose router does not run: %d %s, want 503", got.status, got.body)
	}
	var reply struct {
		Error struct {
			Message string `json:"message"`
			Code    string `json:"code"`
		} `json:"error"`
	}
	if err := json.Unmarshal([]byte(got.body), &reply); err != nil {
		t.Fatalf("the reply is not an error object: %v: %s", err, got.body)
	}
	if reply.Error.Code != "router_failed" {
		t.Errorf("error code = %q, want router_failed: %s", reply.Error.Code, got.body)
	}
	if !strings.Contains(reply.Error.Message, autoPackage) || !strings.Contains(reply.Error.Message, "auto") {
		t.Errorf("the message does not name the package and the model: %q", reply.Error.Message)
	}
	if n := len(r.up.requests()); n != served {
		t.Errorf("the upstream got %d requests after the router failed, want still %d", n, served)
	}
	if st := r.router(autoPackage, "auto"); st.Errors < 1 || st.Decided != 0 {
		t.Errorf("GET /status auto: %+v, want at least 1 error and nothing decided", st)
	}

	direct := r.ask("fast-m", "hello")
	if direct.status != http.StatusOK {
		t.Errorf("a request for a real model while the router is down: %d %s", direct.status, direct.body)
	}
}

func TestRoutersStrategyFromAPackageOrdersTheAccounts(t *testing.T) {
	t.Parallel()
	r := startRouterRig(t, nil, pooledAccounts()...)
	r.install("example-weekly-pacing", weeklyPackage)

	var refused map[string]any
	if code := manage(t, r.base, "PATCH", "/settings", map[string]any{"routing": map[string]any{"strategy": "acme/missing/weekly"}}, &refused); code != http.StatusBadRequest {
		t.Fatalf("PATCH /settings naming a strategy no package offers: %d %v, want 400", code, refused)
	}
	var before mgmt.StrategiesReply
	if code := manage(t, r.base, "GET", "/routing/strategies", nil, &before); code != http.StatusOK || strings.Contains(before.Selected, "acme/missing") {
		t.Fatalf("GET /routing/strategies after the refused PATCH: %d %+v", code, before)
	}

	var reply map[string]any
	if code := manage(t, r.base, "PATCH", "/settings", map[string]any{"routing": map[string]any{"strategy": weeklyName}}, &reply); code != http.StatusOK {
		t.Fatalf("PATCH /settings naming %s: %d %v", weeklyName, code, reply)
	}
	var strategies mgmt.StrategiesReply
	if code := manage(t, r.base, "GET", "/routing/strategies", nil, &strategies); code != http.StatusOK {
		t.Fatalf("GET /routing/strategies: %d", code)
	}
	if strategies.Selected != weeklyName || strategies.InUse != weeklyName {
		t.Errorf("selected %q in use %q, want %s", strategies.Selected, strategies.InUse, weeklyName)
	}
	var listed *mgmt.Strategy
	selected := 0
	for i, s := range strategies.Strategies {
		if s.ID == weeklyName {
			listed = &strategies.Strategies[i]
		}
		if s.Selected {
			selected++
		}
	}
	if listed == nil || !listed.Selected || listed.Package != weeklyPackage || listed.BuiltIn || listed.Title != "Weekly pacing" {
		t.Fatalf("GET /routing/strategies lists %+v for %s", listed, weeklyName)
	}
	if selected != 1 {
		t.Errorf("%d strategies are selected, want 1", selected)
	}

	ids, _ := publicIDs(t, r.base)
	keyOf := map[string]string{"acct-a": "key-a", "acct-b": "key-b"}
	want := keyOf["acct-a"]
	if ids["acct-b"] < ids["acct-a"] {
		want = keyOf["acct-b"]
	}
	for range 4 {
		r.mustAsk("gpt-test", "hello")
	}
	if got := r.upstreamKeys(); !slices.Equal(got, []string{want, want, want, want}) {
		t.Errorf("the upstream got keys %v, want every request on %s, the account the strategy puts first", got, want)
	}

	st := r.status()
	if st.Strategy == nil || st.Strategy.Name != weeklyName || !st.Strategy.Installed {
		t.Errorf("GET /status strategy = %+v, want %s installed", st.Strategy, weeklyName)
	}
	w := r.router(weeklyPackage, "weekly")
	if w.Kind != "strategy" || w.Calls < 1 || w.Decided != w.Calls || w.Errors != 0 || w.Timeouts != 0 || w.Fallbacks != 0 || !w.InUse || w.Breaker != "closed" {
		t.Errorf("GET /status weekly: %+v, want calls above 0, all decided", w)
	}
}

func TestRoutersSlowStrategyFallsBackToTheBuiltInOne(t *testing.T) {
	r := startRouterRig(t, nil, pooledAccounts()...)
	r.install("testrouter", slowPackage)
	r.configure(slowPackage, map[string]any{"sleep_ms": 600})
	var reply map[string]any
	if code := manage(t, r.base, "PATCH", "/settings", map[string]any{"routing": map[string]any{"strategy": slowName}}, &reply); code != http.StatusOK {
		t.Fatalf("PATCH /settings naming %s: %d %v", slowName, code, reply)
	}

	const requests = 3
	for i := range requests {
		got := r.mustAsk("gpt-test", "hello")
		if got.took < 40*time.Millisecond || got.took > 5*time.Second {
			t.Errorf("request %d took %v, want it to have waited for the 50 ms budget and no more", i+1, got.took)
		}
	}
	keys := r.upstreamKeys()
	if len(keys) != requests || !slices.Contains(keys, "key-a") || !slices.Contains(keys, "key-b") {
		t.Errorf("the upstream got keys %v, want the built-in round robin to have used both accounts", keys)
	}
	s := r.router(slowPackage, "slow")
	if s.BudgetMS != 50 || s.Timeouts != requests || s.Fallbacks != requests || s.Calls != requests || s.Decided != 0 || s.Breaker != "closed" || !s.InUse {
		t.Errorf("GET /status slow: %+v, want %d timeouts and %d fallbacks within a 50 ms budget", s, requests, requests)
	}
	if s.LastError == "" {
		t.Errorf("GET /status slow has no last_error")
	}

	r.configure(slowPackage, map[string]any{"sleep_ms": 0})
	before := len(r.up.requests())
	r.mustAsk("gpt-test", "hello")
	s = r.router(slowPackage, "slow")
	if s.Calls != 1 || s.Decided != 1 || s.Timeouts != 0 || len(r.up.requests()) != before+1 {
		t.Errorf("after the program answers in time: %+v", s)
	}
}

func TestInstallingAVirtualModelAnotherPackageAddsSaysWhoGetsIt(t *testing.T) {
	t.Parallel()
	r := startRouterRig(t, nil, autoAccounts()...)
	r.install("example-auto", autoPackage)

	twin := filepath.Join(t.TempDir(), "twin")
	if err := os.CopyFS(twin, os.DirFS(filepath.Join(binDir, "example-auto"))); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(filepath.Join(twin, "pluxy-extension.json"))
	if err != nil {
		t.Fatal(err)
	}
	var manifest map[string]any
	if err := json.Unmarshal(raw, &manifest); err != nil {
		t.Fatal(err)
	}
	manifest["id"] = "acme/auto"
	raw, _ = json.Marshal(manifest)
	if err := os.WriteFile(filepath.Join(twin, "pluxy-extension.json"), raw, 0o644); err != nil {
		t.Fatal(err)
	}

	env := append([]string{"HOME=" + t.TempDir(), "PATH=" + os.Getenv("PATH")}, r.env...)
	res := runCLIInAgreeing(t, binDir, env, "ext", "install", twin)
	want := "acme/auto adds the model auto, which " + autoPackage + " also adds: requests for auto go to acme/auto."
	if res.code != 0 || !strings.Contains(res.stderr, want) {
		t.Fatalf("installing a second package that adds auto: %s\nwant stderr to say %q", res, want)
	}
	res = runCLIIn(t, binDir, env, "ext", "disable", autoPackage)
	if res.code != 0 || strings.Contains(res.stderr, "adds the model") {
		t.Errorf("disabling %s: %s, want no notice", autoPackage, res)
	}
	res = runCLIIn(t, binDir, env, "ext", "enable", autoPackage)
	want = autoPackage + " adds the model auto, which acme/auto also adds: requests for auto go to acme/auto."
	if res.code != 0 || !strings.Contains(res.stderr, want) {
		t.Errorf("enabling %s again: %s\nwant stderr to say %q", autoPackage, res, want)
	}
}

func (r *routerRig) plan(model string, query ...string) mgmt.RouteReply {
	r.t.Helper()
	q := url.Values{"model": {model}}
	for i := 0; i+1 < len(query); i += 2 {
		q.Set(query[i], query[i+1])
	}
	var p mgmt.RouteReply
	if code := manage(r.t, r.base, "GET", "/route?"+q.Encode(), nil, &p); code != http.StatusOK {
		r.t.Fatalf("GET /route?%s: %d", q.Encode(), code)
	}
	return p
}

func TestRoutePlanShowsWhatThePackagesAndTheSessionChoose(t *testing.T) {
	t.Parallel()
	accounts := append(autoAccounts(),
		routerAccount{id: "acct-a", key: "key-a", models: []string{"gpt-test"}},
		routerAccount{id: "acct-b", key: "key-b", models: []string{"gpt-test"}},
		routerAccount{id: "acct-c", key: "key-c", models: []string{"gpt-test"}})
	r := startRouterRig(t, nil, accounts...)
	r.install("testrouter", slowPackage)
	r.install("example-auto", autoPackage)
	r.configure(autoPackage, map[string]any{"strong": "strong-m", "fast": "fast-m"})
	var reply map[string]any
	if code := manage(t, r.base, "PATCH", "/settings", map[string]any{"routing": map[string]any{"strategy": slowName}}, &reply); code != http.StatusOK {
		t.Fatalf("PATCH /settings naming %s: %d %v", slowName, code, reply)
	}

	p := r.plan("gpt-test")
	if len(p.Order) != 3 || p.Order[0].ID != "acct-c" || p.Order[0].Pick != slowName || p.Order[1].ID != "acct-b" {
		t.Fatalf("plan under %s: %+v, want acct-c then acct-b, as the strategy orders them", slowName, p.Order)
	}
	if s := r.router(slowPackage, "slow"); s.Calls != 0 || s.Decided != 0 {
		t.Errorf("GET /status slow after the plan: %+v, want no calls counted", s)
	}
	got := r.mustAsk("gpt-test", "hello", "X-Session-Id", "conversation-1")
	if keys := r.upstreamKeys(); !slices.Equal(keys, []string{"key-c"}) {
		t.Errorf("the request after the plan went to %v, want key-c, the plan's first account", keys)
	}

	bound := r.plan("gpt-test", "session", "conversation-1")
	if bound.Bound == nil || bound.Bound.ID != "acct-c" || bound.Bound.Account != got.account || bound.Order[0].ID != "acct-c" || bound.Order[0].Pick != "session" {
		t.Errorf("plan for the session: bound %+v, order %+v, want acct-c (%s) first", bound.Bound, bound.Order, got.account)
	}
	if none := r.plan("gpt-test", "session", "conversation-2"); none.Bound != nil || none.Session != "conversation-2" {
		t.Errorf("plan for a session with no binding: %+v", none)
	}
	var refused map[string]any
	if code := manage(t, r.base, "GET", "/route?model=gpt-test&session=%01", nil, &refused); code != http.StatusBadRequest {
		t.Errorf("GET /route with a control character in session: %d %v, want 400", code, refused)
	}

	fresh := r.plan("auto")
	if fresh.Virtual != autoPackage+"/auto" || len(fresh.Chain) != 2 || fresh.Chain[0].Model != "fast-m" || fresh.Chain[1].Model != "strong-m" {
		t.Fatalf("plan for auto: virtual %q chain %+v, want fast-m then strong-m", fresh.Virtual, fresh.Chain)
	}
	if len(fresh.Order) != 2 || fresh.Order[0].ID != "acct-fast" || fresh.Order[0].Step != 1 || fresh.Order[1].ID != "acct-strong" || fresh.Order[1].Step != 2 {
		t.Errorf("plan for auto: order %+v", fresh.Order)
	}
	r.mustAsk("auto", "please design the cache", "X-Session-Id", "conversation-3")
	calls := r.router(autoPackage, "auto").Calls
	cont := r.plan("auto", "session", "conversation-3")
	if len(cont.Chain) != 2 || cont.Chain[0].Model != "strong-m" || cont.Bound == nil || cont.Bound.ID != "acct-strong" || cont.Order[0].ID != "acct-strong" {
		t.Errorf("plan for auto in a conversation on strong-m: chain %+v bound %+v order %+v", cont.Chain, cont.Bound, cont.Order)
	}
	next := r.mustAsk("auto", "thanks", "X-Session-Id", "conversation-3")
	if next.model != "strong-m" {
		t.Errorf("the conversation's next request went to %q, want strong-m as the plan said", next.model)
	}
	if after := r.router(autoPackage, "auto").Calls; after != calls+1 {
		t.Errorf("auto's calls went from %d to %d over a plan and a request, want one more", calls, after)
	}
}
