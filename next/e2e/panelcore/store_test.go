package main

import (
	"bufio"
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"testing"
	"time"
)

type storeCore struct {
	base, key string
	sources   storeSources
}

func startStoreCore(t *testing.T) storeCore {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("no git program")
	}
	bin := filepath.Join(t.TempDir(), "panelcore"+exe)
	if out, err := exec.Command("go", "build", "-buildvcs=false", "-o", bin, ".").CombinedOutput(); err != nil {
		t.Fatalf("building panelcore: %v\n%s", err, out)
	}
	var stderr bytes.Buffer
	cmd := exec.Command(bin, "-store")
	cmd.Stderr = &stderr
	stdin, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	line := make(chan string, 1)
	exited := make(chan error, 1)
	go func() {
		s, _ := bufio.NewReader(stdout).ReadString('\n')
		line <- s
		exited <- cmd.Wait()
	}()
	t.Cleanup(func() {
		stdin.Close()
		select {
		case <-exited:
		case <-time.After(30 * time.Second):
			_ = cmd.Process.Kill()
			<-exited
			t.Error("panelcore did not stop when its stdin closed")
		}
	})
	var ready struct {
		Base  string       `json:"base"`
		Key   string       `json:"key"`
		Store storeSources `json:"store"`
	}
	select {
	case s := <-line:
		if err := json.Unmarshal([]byte(s), &ready); err != nil || ready.Base == "" {
			t.Fatalf("panelcore's first line %q: %v\n%s", s, err, stderr.String())
		}
	case <-time.After(5 * time.Minute):
		t.Fatalf("panelcore printed nothing within 5 minutes\n%s", stderr.String())
	}
	return storeCore{base: ready.Base, key: ready.Key, sources: ready.Store}
}

func (c storeCore) call(t *testing.T, method, path, contentType string, body []byte) (int, map[string]any) {
	t.Helper()
	req, err := http.NewRequest(method, c.base+"/v0/management"+path, bytes.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+c.key)
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	resp, err := (&http.Client{Timeout: 30 * time.Second}).Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	var out map[string]any
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatalf("%s %s: %d %s", method, path, resp.StatusCode, raw)
	}
	return resp.StatusCode, out
}

func (c storeCore) install(t *testing.T, request map[string]any) (int, map[string]any) {
	t.Helper()
	body, err := json.Marshal(request)
	if err != nil {
		t.Fatal(err)
	}
	return c.call(t, http.MethodPost, "/packages", "application/json", body)
}

func (c storeCore) get(t *testing.T, path string) map[string]any {
	t.Helper()
	status, body := c.call(t, http.MethodGet, path, "", nil)
	if status != http.StatusOK {
		t.Fatalf("GET %s: %d %v", path, status, body)
	}
	return body
}

func byField(t *testing.T, items any, field string) map[string]map[string]any {
	t.Helper()
	out := map[string]map[string]any{}
	for _, item := range items.([]any) {
		m := item.(map[string]any)
		out[m[field].(string)] = m
	}
	return out
}

func wordList(v any) []string {
	var out []string
	items, _ := v.([]any)
	for _, s := range items {
		out = append(out, s.(string))
	}
	return out
}

func TestPanelcoreStore(t *testing.T) {
	c := startStoreCore(t)

	registries := byField(t, c.get(t, "/registries")["registries"], "name")
	offered := func(registry string) map[string]map[string]any {
		t.Helper()
		r, ok := registries[registry]
		if !ok {
			t.Fatalf("no registry %q", registry)
		}
		if r["error"] != nil {
			t.Fatalf("registry %s could not be read: %v", registry, r["error"])
		}
		return byField(t, r["packages"], "id")
	}
	expectTier := func(registry, tier, signer string, ids ...string) {
		t.Helper()
		got := offered(registry)
		if len(got) != len(ids) && registry != "bundled" {
			t.Errorf("registry %s offers %d packages, want %v", registry, len(got), ids)
		}
		for _, id := range ids {
			p, ok := got[id]
			if !ok {
				t.Errorf("registry %s does not offer %s", registry, id)
				continue
			}
			gotSigner, _ := p["signer"].(string)
			if p["tier"] != tier || gotSigner != signer {
				t.Errorf("%s in %s: tier %v, signer %q; want %s, %q", id, registry, p["tier"], gotSigner, tier, signer)
			}
		}
	}
	expectTier("test", "verified", "test", "acme/quota-pacing", "acme/auto-model", "acme/sunset-themes", "acme/pool-forecast")
	expectTier("community", "unverified", "", "jo/midnight", "jo/low-quota-ping", "jo/count")
	expectTier("bundled", "bundled", "", "pluxy/quota-alerts", "pluxy/cache-keeper", "pluxy/secret-guard")
	if registries["test"]["signer"] != "test" || registries["community"]["signer"] != nil {
		t.Errorf("registry signers: test %v, community %v", registries["test"]["signer"], registries["community"]["signer"])
	}
	if registries["bundled"]["bundled"] != true {
		t.Errorf("the bundled registry is not marked bundled: %v", registries["bundled"])
	}

	test := offered("test")
	titles := map[string]string{
		"acme/quota-pacing": "Quota pacing", "acme/auto-model": "Auto model", "acme/sunset-themes": "Sunset themes", "acme/pool-forecast": "Quota forecast",
	}
	for id, title := range titles {
		if test[id]["title"] != title {
			t.Errorf("%s is titled %v, want %q", id, test[id]["title"], title)
		}
	}
	for id, kinds := range map[string][]string{
		"acme/quota-pacing": {"strategy"}, "acme/sunset-themes": {"theme"}, "acme/pool-forecast": {"piece"},
	} {
		if got := wordList(test[id]["kinds"]); !slices.Equal(got, kinds) {
			t.Errorf("%s adds %v, want %v", id, got, kinds)
		}
	}
	var versions []string
	for _, r := range test["acme/sunset-themes"]["releases"].([]any) {
		versions = append(versions, r.(map[string]any)["version"].(string))
	}
	if !slices.Equal(versions, []string{"1.1.0", "1.0.0"}) {
		t.Errorf("sunset-themes releases %v", versions)
	}
	community := offered("community")
	if got := wordList(community["jo/low-quota-ping"]["permissions"]); !slices.Contains(got, "quota.read") || !slices.Contains(got, "notify") {
		t.Errorf("low-quota-ping permissions %v", got)
	}

	installed := byField(t, c.get(t, "/packages")["packages"], "id")
	wantInstalled := map[string]struct{ tier, signer, registry string }{
		"acme/sunset-themes": {"verified", "test", "test"},
		"jo/count":           {"unverified", "", "community"},
		"pluxy/quota-alerts": {"bundled", "", "bundled"},
	}
	for id, want := range wantInstalled {
		p, ok := installed[id]
		if !ok {
			t.Errorf("%s is not installed", id)
			continue
		}
		signer, _ := p["signer"].(string)
		if p["tier"] != want.tier || signer != want.signer || p["registry"] != want.registry || p["enabled"] != true {
			t.Errorf("%s: %v", id, p)
		}
	}
	for _, id := range []string{"acme/quota-pacing", "acme/auto-model", "acme/pool-forecast", "jo/midnight", "jo/low-quota-ping", "pluxy/cache-keeper", "pluxy/secret-guard"} {
		if _, ok := installed[id]; ok {
			t.Errorf("%s is installed at start", id)
		}
	}
	sunset := installed["acme/sunset-themes"]
	if sunset["version"] != "1.0.0" || sunset["update"] != "1.1.0" {
		t.Errorf("sunset-themes: version %v, update %v; want 1.0.0 with 1.1.0 offered", sunset["version"], sunset["update"])
	}
	updates := c.get(t, "/packages/updates")["updates"].([]any)
	if len(updates) != 1 || updates[0].(map[string]any)["id"] != "acme/sunset-themes" || updates[0].(map[string]any)["version"] != "1.1.0" {
		t.Errorf("update check: %v", updates)
	}

	archive, err := os.ReadFile(c.sources.File)
	if err != nil {
		t.Fatal(err)
	}
	sources := []struct {
		id      string
		install func(allow bool) (int, map[string]any)
	}{
		{"local/paper", func(allow bool) (int, map[string]any) {
			return c.install(t, map[string]any{"source": map[string]any{"kind": "folder", "path": c.sources.Folder}, "enable": true, "allow_unverified": allow})
		}},
		{"local/forest", func(allow bool) (int, map[string]any) {
			return c.install(t, map[string]any{"source": map[string]any{"kind": "git", "url": c.sources.Git}, "enable": true, "allow_unverified": allow})
		}},
		{"local/ink", func(allow bool) (int, map[string]any) {
			q := url.Values{"enable": {"true"}, "allow_unverified": {map[bool]string{true: "true", false: "false"}[allow]}}
			return c.call(t, http.MethodPost, "/packages/upload?"+q.Encode(), "application/gzip", archive)
		}},
	}
	for _, s := range sources {
		status, body := s.install(false)
		if e, _ := body["error"].(map[string]any); status != http.StatusConflict || e["code"] != "unverified" || body["gate"] == nil {
			t.Fatalf("%s without consent: %d %v", s.id, status, body)
		}
		if _, ok := byField(t, c.get(t, "/packages")["packages"], "id")[s.id]; ok {
			t.Fatalf("%s was installed without consent", s.id)
		}
		if status, body = s.install(true); status != http.StatusOK {
			t.Fatalf("%s with consent: %d %v", s.id, status, body)
		}
		p, ok := byField(t, c.get(t, "/packages")["packages"], "id")[s.id]
		if !ok || p["tier"] != "unverified" || p["enabled"] != true || p["state"] != "active" || !slices.Equal(wordList(p["kinds"]), []string{"theme"}) {
			t.Errorf("%s after install: %v", s.id, p)
		}
	}
}
