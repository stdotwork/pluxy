package core

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/stdotwork/pluxy/next/internal/cred"
	"github.com/stdotwork/pluxy/next/internal/route"
	"github.com/stdotwork/pluxy/next/internal/server"
	"github.com/stdotwork/pluxy/next/management"
	"github.com/stdotwork/pluxy/next/protocol"
)

const managementKeyWhy = "pluxy keeps its own management key: it guards every client of core, and an import does not change it; change it with POST /v0/management/management-key/rotate"

func importCall(t *testing.T, c *Core, key string, body any) (int, management.ImportReport, string) {
	t.Helper()
	b, _ := json.Marshal(body)
	req := httptest.NewRequest(http.MethodPost, "/v0/management/setup/import", bytes.NewReader(b))
	req.Header.Set("Authorization", "Bearer "+key)
	req.RemoteAddr = "127.0.0.1:12345"
	rec := httptest.NewRecorder()
	c.Management().ServeHTTP(rec, req)
	var rep management.ImportReport
	_ = json.Unmarshal(rec.Body.Bytes(), &rep)
	return rec.Code, rep, rec.Body.String()
}

func folderState(t *testing.T, dir string) map[string]string {
	t.Helper()
	out := map[string]string{}
	_ = filepath.WalkDir(dir, func(p string, d os.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			b, _ := os.ReadFile(p)
			out[p] = string(b)
		}
		return nil
	})
	return out
}

func TestSetupImport(t *testing.T) {
	setTestHome(t)
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "config.json")
	cfg := `{"listen":"127.0.0.1:0","client_keys":["fake-client-key-1"],"management_key":"fake-mgmt-key"}`
	writeTestFile(t, cfgPath, cfg)
	cpa := t.TempDir()
	auths := filepath.Join(cpa, "auths")
	writeTestFile(t, filepath.Join(auths, "claude-a.json"), `{"type": "claude", "access_token": "fake-claude"}`)
	writeTestFile(t, filepath.Join(auths, "antigravity-a.json"), `{"type": "antigravity", "access_token": "fake-ag", "refresh_token": "fake-ag-refresh", "project_id": "fake-project"}`)
	writeTestFile(t, filepath.Join(auths, "claude-api-key-1.json"), `{"type": "claude", "access_token": "fake-collide"}`)
	writeTestFile(t, filepath.Join(cpa, "config.yaml"), `
port: 8317
api-keys: [fake-cpa-client-key]
remote-management: {secret-key: "$2a$10$abcdefghijklmnopqrstuuAbCdEfGhIjKlMnOpQrStUvWxYz01234"}
auth-dir: auths
debug: on
claude-api-key:
  - {api-key: fake-claude-key}
`)
	c, err := Start(Options{ConfigPath: cfgPath, SafeMode: true})
	if err != nil {
		t.Fatal(err)
	}
	defer c.Stop()
	creds := c.Config().CredentialsDir
	before, credsBefore := folderState(t, dir), folderState(t, creds)

	req := management.SetupImportRequest{Config: filepath.Join(cpa, "config.yaml"), DryRun: true}
	code, rep, body := importCall(t, c, "fake-mgmt-key", req)
	if code != http.StatusOK || !rep.DryRun {
		t.Fatalf("dry run: %d %s", code, body)
	}
	if after := folderState(t, dir); !mapsEqual(before, after) {
		t.Errorf("the dry run changed core's folder")
	}
	if after := folderState(t, creds); !mapsEqual(credsBefore, after) {
		t.Errorf("the dry run changed the credential store")
	}
	names := func(rows []management.ImportRow) []string {
		var out []string
		for _, r := range rows {
			out = append(out, strings.TrimSpace(r.What+" "+r.Name))
		}
		return out
	}
	wantRows := func() map[string][]management.ImportRow {
		keepWith := `"listen": "0.0.0.0:8317" in pluxy's config file, then restart core`
		listen := func(what, from string) management.ImportRow {
			return management.ImportRow{What: what, From: from, To: "127.0.0.1:0",
				Why: "core keeps listening on 127.0.0.1:0: listen cannot change while core runs", KeepWith: keepWith}
		}
		return map[string][]management.ImportRow{
			"brought": {
				{What: "api-keys", As: "1 client key"},
				{What: "claude-api-key[0]", As: "pluxy/claude account claude-api-key-1"},
				{What: "auth-dir", Why: "the folder's accounts go into pluxy's credential store; pluxy keeps no auth folder"},
				{What: "auth file", Name: "antigravity-a.json", As: "pluxy/antigravity account antigravity-a"},
				{What: "auth file", Name: "claude-a.json", As: "pluxy/claude account claude-a"},
			},
			"changed": {
				listen("server.host", "(not set: every interface)"),
				listen("port", "0.0.0.0:8317"),
			},
			"not_brought": {
				{What: "remote-management.secret-key", Why: managementKeyWhy},
				{What: "debug", Why: "this core writes no debug-level log lines"},
				{What: "auth file", Name: "claude-api-key-1.json", Why: `the config already has an account "claude-api-key-1"`},
			},
		}
	}
	check := func(rep management.ImportReport) {
		t.Helper()
		want := wantRows()
		for list, got := range map[string][]management.ImportRow{"brought": rep.Brought, "changed": rep.Changed, "not_brought": rep.NotBrought} {
			if !reflect.DeepEqual(got, want[list]) {
				t.Errorf("%s:\ngot  %+v\nwant %+v", list, got, want[list])
			}
		}
		wantNeeds := []management.ImportNeed{
			{Pick: "pluxy/antigravity", Why: "1 account needs it"},
			{Pick: "pluxy/claude", Why: "2 accounts need it"},
		}
		if !reflect.DeepEqual(rep.Needs, wantNeeds) {
			t.Errorf("needs:\ngot  %+v\nwant %+v", rep.Needs, wantNeeds)
		}
	}
	check(rep)
	if strings.Contains(body, "$2a$") || strings.Contains(body, "fake-claude") || strings.Contains(body, "fake-ag") || strings.Contains(body, "fake-cpa-client-key") {
		t.Errorf("the report holds a secret: %s", body)
	}

	code, rep, body = importCall(t, c, "fake-mgmt-key", management.SetupImportRequest{Config: req.Config})
	if code != http.StatusOK || rep.DryRun {
		t.Fatalf("import: %d %s", code, body)
	}
	check(rep)
	got := c.Config()
	if !server.KeyMatches(got.ManagementKey, "fake-mgmt-key") {
		t.Errorf("core's management key became %q, want the one it had", got.ManagementKey)
	}
	if !slices.Contains(got.ClientKeys, "fake-cpa-client-key") || !slices.Contains(got.ClientKeys, "fake-client-key-1") {
		t.Errorf("client keys %v", got.ClientKeys)
	}
	if got.Listen != "127.0.0.1:0" {
		t.Errorf("listen changed to %s", got.Listen)
	}
	ids := map[string]bool{}
	for _, a := range got.Accounts() {
		ids[a.ID] = true
	}
	for _, r := range c.creds.Records() {
		ids[r.ID] = true
	}
	if !ids["claude-api-key-1"] || !ids["claude-a"] || !ids["antigravity-a"] {
		t.Errorf("accounts %v", ids)
	}

	req.DryRun = false
	code, rep, body = importCall(t, c, "fake-mgmt-key", req)
	if code != http.StatusOK {
		t.Fatalf("second import: %d %s", code, body)
	}
	for _, it := range []string{"claude-api-key[0]", "auth file claude-a.json"} {
		if !slices.Contains(names(rep.NotBrought), it) {
			t.Errorf("second import: %s is not under not_brought: %s", it, body)
		}
	}
}

func TestSetupImportKeepsManagementKey(t *testing.T) {
	for _, tc := range []struct{ name, doc string }{
		{"plain", "remote-management: {secret-key: fake-cpa-key}\n"},
		{"bcrypt", "remote-management: {secret-key: \"$2a$10$abcdefghijklmnopqrstuuAbCdEfGhIjKlMnOpQrStUvWxYz01234\"}\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			setTestHome(t)
			dir := t.TempDir()
			cfgPath := filepath.Join(dir, "config.json")
			writeTestFile(t, cfgPath, `{"listen":"127.0.0.1:0","client_keys":["fake-client-key-1"],"management_key":"fake-mgmt-key"}`)
			cpa := t.TempDir()
			writeTestFile(t, filepath.Join(cpa, "config.yaml"), tc.doc)
			c, err := Start(Options{ConfigPath: cfgPath, SafeMode: true})
			if err != nil {
				t.Fatal(err)
			}
			defer c.Stop()
			had := c.Config().ManagementKey

			code, rep, body := importCall(t, c, "fake-mgmt-key", management.SetupImportRequest{Config: filepath.Join(cpa, "config.yaml")})
			if code != http.StatusOK || rep.DryRun {
				t.Fatalf("import: %d %s", code, body)
			}
			if got := c.Config().ManagementKey; got != had {
				t.Errorf("core's management key became %q, want the one it had", got)
			}
			b, err := os.ReadFile(cfgPath)
			if err != nil {
				t.Fatal(err)
			}
			if !strings.Contains(string(b), `"management_key":"`+had+`"`) {
				t.Errorf("the config file wrote another management key: %s", b)
			}
			i := slices.IndexFunc(rep.NotBrought, func(r management.ImportRow) bool { return r.What == "remote-management.secret-key" })
			if i < 0 {
				t.Fatalf("the file's management key has no not-brought row: %s", body)
			}
			if why := rep.NotBrought[i].Why; !strings.Contains(why, "pluxy keeps its own management key") || !strings.Contains(why, "POST /v0/management/management-key/rotate") {
				t.Errorf("why %q", why)
			}
			for _, r := range rep.Changed {
				if r.What == "remote-management.secret-key" {
					t.Errorf("the file's management key is reported changed, to %q", r.To)
				}
			}

			greq := httptest.NewRequest(http.MethodGet, "/v0/management/config", nil)
			greq.Header.Set("Authorization", "Bearer fake-mgmt-key")
			greq.RemoteAddr = "127.0.0.1:12345"
			rec := httptest.NewRecorder()
			c.Management().ServeHTTP(rec, greq)
			if rec.Code != http.StatusOK {
				t.Errorf("a management call with the key core had: %d %s", rec.Code, rec.Body.String())
			}
		})
	}
}

func TestSetupImportKeepsCoreListen(t *testing.T) {
	setTestHome(t)
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "config.json")
	writeTestFile(t, cfgPath, `{"listen":"0.0.0.0:0","client_keys":["fake-client-key-1"],"management_key":"fake-mgmt-key"}`)
	cpa := t.TempDir()
	writeTestFile(t, filepath.Join(cpa, "config.yaml"), "port: 8317\n")
	c, err := Start(Options{ConfigPath: cfgPath, SafeMode: true})
	if err != nil {
		t.Fatal(err)
	}
	defer c.Stop()
	want := c.Config().Listen
	for _, dry := range []bool{true, false} {
		code, rep, body := importCall(t, c, "fake-mgmt-key", management.SetupImportRequest{Config: filepath.Join(cpa, "config.yaml"), DryRun: dry})
		if code != http.StatusOK {
			t.Fatalf("dry %v: %d %s", dry, code, body)
		}
		rows := map[string]management.ImportRow{}
		for _, r := range rep.Changed {
			rows[r.What] = r
		}
		for _, what := range []string{"server.host", "port"} {
			r, ok := rows[what]
			if !ok {
				t.Fatalf("dry %v: %s is not under changed: %s", dry, what, body)
			}
			if !strings.Contains(r.From, "every interface") && r.From != "0.0.0.0:8317" {
				t.Errorf("dry %v: %s from %q", dry, what, r.From)
			}
			if r.To != want {
				t.Errorf("dry %v: %s to %q, want core's %q: %s", dry, what, r.To, want, body)
			}
			if !strings.Contains(r.Why, "core keeps listening on "+want) {
				t.Errorf("dry %v: %s why %q", dry, what, r.Why)
			}
			if !strings.Contains(r.KeepWith, `"listen": "0.0.0.0:8317"`) {
				t.Errorf("dry %v: %s keep_with %q", dry, what, r.KeepWith)
			}
		}
	}
}

func TestSetupImportChangesOnlyWhatTheFileSets(t *testing.T) {
	setTestHome(t)
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "config.json")
	writeTestFile(t, cfgPath, `{
		"listen": "127.0.0.1:0", "client_keys": ["fake-client-key-1"], "management_key": "fake-mgmt-key",
		"routing": {"session_affinity": {"enabled": true, "ttl_ms": 900000}, "request_retry": 2},
		"usage": {"keep_days": 7, "max_events": 1234},
		"logs": {"error_logs_max_files": 3}}`)
	cpa := t.TempDir()
	writeTestFile(t, filepath.Join(cpa, "config.yaml"), "logging-to-file: true\nusage-statistics-enabled: true\n")
	c, err := Start(Options{ConfigPath: cfgPath, SafeMode: true})
	if err != nil {
		t.Fatal(err)
	}
	defer c.Stop()

	read := func() map[string]any {
		t.Helper()
		b, err := os.ReadFile(cfgPath)
		if err != nil {
			t.Fatal(err)
		}
		var got map[string]any
		if err := json.Unmarshal(b, &got); err != nil {
			t.Fatal(err)
		}
		return got
	}
	before := read()
	code, _, body := importCall(t, c, "fake-mgmt-key", management.SetupImportRequest{Config: filepath.Join(cpa, "config.yaml")})
	if code != http.StatusOK {
		t.Fatalf("import: %d %s", code, body)
	}
	after := read()

	usage, _ := after["usage"].(map[string]any)
	logs, _ := after["logs"].(map[string]any)
	if usage["enabled"] != true || logs["to_file"] != true {
		t.Errorf("the file's settings are not brought: usage %v, logs %v", usage, logs)
	}
	for _, m := range []map[string]any{before, after} {
		if u, ok := m["usage"].(map[string]any); ok {
			delete(u, "enabled")
		}
		if l, ok := m["logs"].(map[string]any); ok {
			delete(l, "to_file")
		}
	}
	if !reflect.DeepEqual(before, after) {
		t.Errorf("the import changed more than the file set:\nbefore %v\nafter  %v", before, after)
	}
	if usage["keep_days"] != float64(7) || usage["max_events"] != float64(1234) || logs["error_logs_max_files"] != float64(3) {
		t.Errorf("fields the file does not set were lost: usage %v, logs %v", usage, logs)
	}
	routing, _ := after["routing"].(map[string]any)
	if affinity, _ := routing["session_affinity"].(map[string]any); affinity["enabled"] != true || affinity["ttl_ms"] != float64(900000) {
		t.Errorf("routing.session_affinity %v", affinity)
	}
	if routing["request_retry"] != float64(2) {
		t.Errorf("routing.request_retry %v", routing["request_retry"])
	}
}

func TestSetupImportKeepsCoreAffinityTTL(t *testing.T) {
	setTestHome(t)
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "config.json")
	writeTestFile(t, cfgPath, `{
		"listen": "127.0.0.1:0", "client_keys": ["fake-client-key-1"], "management_key": "fake-mgmt-key",
		"routing": {"session_affinity": {"enabled": true, "ttl_ms": 900000}}}`)
	cpa := t.TempDir()
	writeTestFile(t, filepath.Join(cpa, "config.yaml"), "routing: {session-affinity: true}\n")
	c, err := Start(Options{ConfigPath: cfgPath, SafeMode: true})
	if err != nil {
		t.Fatal(err)
	}
	defer c.Stop()
	code, rep, body := importCall(t, c, "fake-mgmt-key", management.SetupImportRequest{Config: filepath.Join(cpa, "config.yaml")})
	if code != http.StatusOK {
		t.Fatalf("import: %d %s", code, body)
	}
	b, err := os.ReadFile(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	var got struct {
		Routing struct {
			SessionAffinity struct {
				Enabled bool   `json:"enabled"`
				TTLMS   *int64 `json:"ttl_ms"`
			} `json:"session_affinity"`
		} `json:"routing"`
	}
	if err := json.Unmarshal(b, &got); err != nil {
		t.Fatal(err)
	}
	aff := got.Routing.SessionAffinity
	if !aff.Enabled {
		t.Errorf("the file turned session affinity on but core's is off: %s", b)
	}
	if aff.TTLMS == nil || *aff.TTLMS != 900000 {
		t.Errorf("the import set a TTL the file does not set: %s", b)
	}
	if i := slices.IndexFunc(rep.Brought, func(r management.ImportRow) bool { return r.What == "routing.session-affinity" }); i < 0 {
		t.Errorf("the setting is not under brought: %s", body)
	}
}

func TestSetupImportLamplighterIgnition(t *testing.T) {
	setTestHome(t)
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "config.json")
	writeTestFile(t, cfgPath, `{
		"listen": "127.0.0.1:0", "client_keys": ["fake-client-key-1"], "management_key": "fake-mgmt-key",
		"routing": {"ignition": {"enabled": false, "grace_ms": 5000, "accounts": {"mine": {"enabled": false}}}}}`)
	cpa := t.TempDir()
	writeTestFile(t, filepath.Join(cpa, "config.yaml"), `plugins:
  enabled: true
  configs:
    lamplighter:
      enabled: true
      ignition: {start_hour: 6}
      providers:
        antigravity: {ignite: true, groups: [Gemini]}
`)
	c, err := Start(Options{ConfigPath: cfgPath, SafeMode: true})
	if err != nil {
		t.Fatal(err)
	}
	defer c.Stop()
	code, _, body := importCall(t, c, "fake-mgmt-key", management.SetupImportRequest{Config: filepath.Join(cpa, "config.yaml")})
	if code != http.StatusOK {
		t.Fatalf("import: %d %s", code, body)
	}
	b, err := os.ReadFile(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	var file struct {
		Routing struct {
			Ignition *struct {
				Enabled    bool   `json:"enabled"`
				StartHour  *int   `json:"start_hour"`
				GraceMS    *int64 `json:"grace_ms"`
				Extensions map[string]struct {
					Enabled *bool             `json:"enabled"`
					Windows map[string]string `json:"windows"`
				} `json:"extensions"`
				Accounts map[string]struct {
					Enabled *bool `json:"enabled"`
				} `json:"accounts"`
			} `json:"ignition"`
		} `json:"routing"`
	}
	if err := json.Unmarshal(b, &file); err != nil {
		t.Fatal(err)
	}
	ig := file.Routing.Ignition
	if ig == nil || !ig.Enabled || ig.StartHour == nil || *ig.StartHour != 6 || ig.GraceMS == nil || *ig.GraceMS != 5000 {
		t.Fatalf("routing.ignition after the import: %s", b)
	}
	for _, ext := range []string{"pluxy/claude", "pluxy/codex", "pluxy/antigravity"} {
		if e, ok := ig.Extensions[ext]; !ok || e.Enabled != nil && !*e.Enabled {
			t.Errorf("ignition is not on for %s's accounts: %s", ext, b)
		}
	}
	if a, ok := ig.Accounts["mine"]; !ok || a.Enabled == nil || *a.Enabled {
		t.Errorf("the import turned on an account core had turned off: %s", b)
	}
	if w := ig.Extensions["pluxy/antigravity"].Windows; len(w) != 1 {
		t.Errorf("antigravity windows = %v", w)
	}
}

func TestSetupImportGivesFilesWithTheSameIDTheirOwn(t *testing.T) {
	setTestHome(t)
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "config.json")
	writeTestFile(t, cfgPath, `{"listen":"127.0.0.1:0","client_keys":["fake-client-key-1"],"management_key":"fake-mgmt-key"}`)
	cpa := t.TempDir()
	writeTestFile(t, filepath.Join(cpa, "auths", "a b.json"), `{"type": "claude", "access_token": "fake-1"}`)
	writeTestFile(t, filepath.Join(cpa, "auths", "a-b.json"), `{"type": "claude", "access_token": "fake-2"}`)
	writeTestFile(t, filepath.Join(cpa, "config.yaml"), "auth-dir: auths\n")
	c, err := Start(Options{ConfigPath: cfgPath, SafeMode: true})
	if err != nil {
		t.Fatal(err)
	}
	defer c.Stop()
	req := management.SetupImportRequest{Config: filepath.Join(cpa, "config.yaml")}
	req.DryRun = true
	code, dry, body := importCall(t, c, "fake-mgmt-key", req)
	if code != http.StatusOK {
		t.Fatalf("dry run: %d %s", code, body)
	}
	req.DryRun = false
	code, real, body := importCall(t, c, "fake-mgmt-key", req)
	if code != http.StatusOK {
		t.Fatalf("import: %d %s", code, body)
	}
	if !reflect.DeepEqual(dry.Brought, real.Brought) || !reflect.DeepEqual(dry.Changed, real.Changed) || !reflect.DeepEqual(dry.NotBrought, real.NotBrought) {
		t.Errorf("the dry run's lists differ from the import's:\ndry  %+v\nreal %+v", dry, real)
	}
	if len(real.NotBrought) != 0 {
		t.Errorf("not brought %+v", real.NotBrought)
	}
	var ids []string
	for _, r := range c.creds.Records() {
		ids = append(ids, r.ID)
	}
	slices.Sort(ids)
	if want := []string{"a-b", "a-b-8d7854"}; !slices.Equal(ids, want) {
		t.Errorf("accounts %v, want %v", ids, want)
	}
}

func TestSetupImportDryRunRefusesWhatTheImportRefuses(t *testing.T) {
	setTestHome(t)
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "config.json")
	writeTestFile(t, cfgPath, `{"listen":"127.0.0.1:0","client_keys":["fake-client-key-1"],"management_key":"fake-mgmt-key"}`)
	cpa := t.TempDir()
	writeTestFile(t, filepath.Join(cpa, "config.yaml"), "drop_policy: bogus\n")
	c, err := Start(Options{ConfigPath: cfgPath, SafeMode: true})
	if err != nil {
		t.Fatal(err)
	}
	defer c.Stop()
	before, err := os.ReadFile(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	var bodies []string
	for _, dry := range []bool{true, false} {
		code, _, body := importCall(t, c, "fake-mgmt-key", management.SetupImportRequest{Config: filepath.Join(cpa, "config.yaml"), DryRun: dry})
		if code != http.StatusUnprocessableEntity || !strings.Contains(body, "drop_policy must be") {
			t.Errorf("dry %v: %d %s", dry, code, body)
		}
		bodies = append(bodies, body)
	}
	if bodies[0] != bodies[1] {
		t.Errorf("the dry run and the import refuse differently:\ndry  %s\nreal %s", bodies[0], bodies[1])
	}
	if after, err := os.ReadFile(cfgPath); err != nil || !bytes.Equal(before, after) {
		t.Errorf("the refused import changed core's config: %v", err)
	}
}

func TestSetupImportTLS(t *testing.T) {
	t.Run("unloadable kept as is", func(t *testing.T) {
		setTestHome(t)
		dir := t.TempDir()
		cfgPath := filepath.Join(dir, "config.json")
		writeTestFile(t, cfgPath, `{"listen":"127.0.0.1:0","client_keys":["fake-client-key-1"],"management_key":"fake-mgmt-key"}`)
		cpa := t.TempDir()
		writeTestFile(t, filepath.Join(cpa, "config.yaml"), "server:\n  tls:\n    enable: true\n    cert: missing.pem\n    key: missing.key\n")
		c, err := Start(Options{ConfigPath: cfgPath, SafeMode: true})
		if err != nil {
			t.Fatal(err)
		}
		defer c.Stop()

		req := management.SetupImportRequest{Config: filepath.Join(cpa, "config.yaml"), DryRun: true}
		code, dry, body := importCall(t, c, "fake-mgmt-key", req)
		if code != http.StatusOK {
			t.Fatalf("dry run: %d %s", code, body)
		}
		req.DryRun = false
		code, real, body := importCall(t, c, "fake-mgmt-key", req)
		if code != http.StatusOK {
			t.Fatalf("import: %d %s", code, body)
		}
		if !reflect.DeepEqual(dry.Brought, real.Brought) || !reflect.DeepEqual(dry.Changed, real.Changed) || !reflect.DeepEqual(dry.NotBrought, real.NotBrought) {
			t.Errorf("dry and real differ:\ndry  %+v\nreal %+v", dry, real)
		}
		if !slices.ContainsFunc(real.NotBrought, func(r management.ImportRow) bool {
			return r.What == "server.tls.enable" && strings.Contains(r.Why, "missing.pem")
		}) {
			t.Errorf("not_brought = %+v, want server.tls.enable naming missing.pem", real.NotBrought)
		}
		if b, _ := os.ReadFile(cfgPath); strings.Contains(string(b), "missing.pem") {
			t.Errorf("unloadable tls was written to config:\n%s", b)
		}
		if c.Config().TLS.Enable || c.cur.Load().fileTLS.Enable {
			t.Errorf("tls changed: running %+v, file %+v", c.Config().TLS, c.cur.Load().fileTLS)
		}
	})

	t.Run("loadable waits for restart", func(t *testing.T) {
		setTestHome(t)
		dir := t.TempDir()
		cfgPath := filepath.Join(dir, "config.json")
		writeTestFile(t, cfgPath, `{"listen":"127.0.0.1:0","client_keys":["fake-client-key-1"],"management_key":"fake-mgmt-key"}`)
		cpa := t.TempDir()
		certPath, keyPath := filepath.Join(cpa, "cert.pem"), filepath.Join(cpa, "key.pem")
		writeSelfSignedPair(t, certPath, keyPath)
		writeTestFile(t, filepath.Join(cpa, "config.yaml"), "server:\n  tls:\n    enable: true\n    cert: cert.pem\n    key: key.pem\n")
		c, err := Start(Options{ConfigPath: cfgPath, SafeMode: true})
		if err != nil {
			t.Fatal(err)
		}
		defer c.Stop()

		req := management.SetupImportRequest{Config: filepath.Join(cpa, "config.yaml"), DryRun: true}
		code, dry, body := importCall(t, c, "fake-mgmt-key", req)
		if code != http.StatusOK {
			t.Fatalf("dry run: %d %s", code, body)
		}
		req.DryRun = false
		code, real, body := importCall(t, c, "fake-mgmt-key", req)
		if code != http.StatusOK {
			t.Fatalf("import: %d %s", code, body)
		}
		if !reflect.DeepEqual(dry.Brought, real.Brought) || !reflect.DeepEqual(dry.Changed, real.Changed) || !reflect.DeepEqual(dry.NotBrought, real.NotBrought) {
			t.Errorf("dry and real differ:\ndry  %+v\nreal %+v", dry, real)
		}
		if !slices.ContainsFunc(real.Changed, func(r management.ImportRow) bool {
			return r.What == "server.tls.enable" && strings.Contains(r.Why, "next time pluxy starts")
		}) {
			t.Errorf("changed = %+v, want server.tls.enable waiting for restart", real.Changed)
		}
		if c.Config().TLS.Enable || !c.cur.Load().fileTLS.Enable || c.cur.Load().fileTLS.Cert != certPath || c.cur.Load().fileTLS.Key != keyPath {
			t.Errorf("tls after import: running %+v, file %+v", c.Config().TLS, c.cur.Load().fileTLS)
		}
	})
}

func TestSetupImportAuthDirRow(t *testing.T) {
	setTestHome(t)
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "config.json")
	writeTestFile(t, cfgPath, `{"listen":"127.0.0.1:0","client_keys":["fake-client-key-1"],"management_key":"fake-mgmt-key"}`)
	cpa := t.TempDir()
	older, v8 := filepath.Join(cpa, "older"), filepath.Join(cpa, "v8")
	writeTestFile(t, filepath.Join(cpa, "config.yaml"), "auth-dir: "+older+"\noauth: {auth-dir: "+v8+"}\n")
	c, err := Start(Options{ConfigPath: cfgPath, SafeMode: true})
	if err != nil {
		t.Fatal(err)
	}
	defer c.Stop()
	code, rep, body := importCall(t, c, "fake-mgmt-key", management.SetupImportRequest{Config: filepath.Join(cpa, "config.yaml"), DryRun: true})
	if code != http.StatusOK {
		t.Fatalf("dry run: %d %s", code, body)
	}
	rows := map[string]management.ImportRow{}
	for _, r := range append(append(append([]management.ImportRow{}, rep.Brought...), rep.Changed...), rep.NotBrought...) {
		rows[r.What] = r
	}
	if r := rows["oauth.auth-dir"]; !strings.Contains(r.Why, "the folder "+v8+" is not there") {
		t.Errorf("oauth.auth-dir row %+v: the folder it names is not reported", r)
	}
	if r := rows["auth-dir"]; !strings.Contains(r.Why, "the file sets oauth.auth-dir too") {
		t.Errorf("auth-dir row %+v: it lost its own reason", r)
	}
	if !slices.ContainsFunc(rep.NotBrought, func(r management.ImportRow) bool { return r.What == "oauth.auth-dir" }) {
		t.Errorf("oauth.auth-dir is not under not_brought: %s", body)
	}
}

func TestSetupImportBringsPools(t *testing.T) {
	setTestHome(t)
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "config.json")
	writeTestFile(t, cfgPath, `{"listen":"127.0.0.1:0","client_keys":["fake-client-key-1"],"management_key":"fake-mgmt-key"}`)
	cpa := t.TempDir()
	writeTestFile(t, filepath.Join(cpa, "config.yaml"), `openai-compatibility:
  - name: p
    base-url: https://compat.example.com/v1
    api-key-entries: [{api-key: fake-1}]
    models:
      - {name: y, alias: x}
      - {name: z, alias: x}
      - {name: w, alias: y}
      - {name: v, alias: y}
`)
	c, err := Start(Options{ConfigPath: cfgPath, SafeMode: true})
	if err != nil {
		t.Fatal(err)
	}
	defer c.Stop()
	code, _, body := importCall(t, c, "fake-mgmt-key", management.SetupImportRequest{Config: filepath.Join(cpa, "config.yaml")})
	if code != http.StatusOK || strings.Contains(body, "chain") {
		t.Errorf("import: %d %s", code, body)
	}
	var written struct {
		Extensions map[string]struct {
			Accounts []struct {
				ID     string             `json:"id"`
				Models []route.ModelEntry `json:"models"`
			} `json:"accounts"`
		} `json:"extensions"`
	}
	b, err := os.ReadFile(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(b, &written); err != nil {
		t.Fatal(err)
	}
	accounts := written.Extensions["pluxy/openai-compatible"].Accounts
	want := []route.ModelEntry{{Name: "y", Alias: "x"}, {Name: "z", Alias: "x"}, {Name: "w", Alias: "y"}, {Name: "v", Alias: "y"}}
	if len(accounts) != 1 || !slices.Equal(accounts[0].Models, want) {
		t.Errorf("imported accounts %+v, want one with the models %v\n%s", accounts, want, b)
	}
}

func TestSetupImportAuthDirNotKept(t *testing.T) {
	setTestHome(t)
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "config.json")
	writeTestFile(t, cfgPath, `{"listen":"127.0.0.1:0","client_keys":["fake-client-key-1"],"management_key":"fake-mgmt-key"}`)
	cpa := t.TempDir()
	writeTestFile(t, filepath.Join(cpa, "auths", "claude-a.json"), `{"type": "claude", "access_token": "fake"}`)
	cpaCfg := filepath.Join(cpa, "config.yaml")
	writeTestFile(t, cpaCfg, "auth-dir: auths\n")
	c, err := Start(Options{ConfigPath: cfgPath, SafeMode: true})
	if err != nil {
		t.Fatal(err)
	}
	defer c.Stop()
	code, rep, body := importCall(t, c, "fake-mgmt-key", management.SetupImportRequest{Config: cpaCfg, DryRun: true})
	if code != http.StatusOK {
		t.Fatalf("dry run: %d %s", code, body)
	}
	const wantWhy = "the folder's accounts go into pluxy's credential store; pluxy keeps no auth folder"
	row := slices.IndexFunc(rep.Brought, func(r management.ImportRow) bool { return r.What == "auth-dir" })
	if row < 0 || rep.Brought[row].Why != wantWhy {
		t.Errorf("auth-dir row = %+v, want Why %q\n%s", rep.Brought, wantWhy, body)
	}
	if row >= 0 && strings.Contains(rep.Brought[row].Why, "--auth-dir") {
		t.Errorf("auth-dir row claims --auth-dir is needed: %q", rep.Brought[row].Why)
	}
	code, _, body = importCall(t, c, "fake-mgmt-key", management.SetupImportRequest{Config: cpaCfg})
	if code != http.StatusOK {
		t.Fatalf("first import: %d %s", code, body)
	}
	writeTestFile(t, filepath.Join(cpa, "auths", "claude-b.json"), `{"type": "claude", "access_token": "fake-b"}`)
	code, rep, body = importCall(t, c, "fake-mgmt-key", management.SetupImportRequest{Config: cpaCfg})
	if code != http.StatusOK {
		t.Fatalf("second import: %d %s", code, body)
	}
	if !slices.ContainsFunc(rep.Brought, func(r management.ImportRow) bool { return r.What == "auth file" && r.Name == "claude-b.json" }) {
		t.Errorf("second import without --auth-dir did not read config's auth-dir again: %s", body)
	}
}

func TestSetupImportKeepsExtensionAccounts(t *testing.T) {
	setTestHome(t)
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "config.json")
	writeTestFile(t, cfgPath, `{"listen":"127.0.0.1:0","client_keys":["fake-client-key-1"],"management_key":"fake-mgmt-key",
		"extensions":{"pluxy/claude":{"accounts":[{"id":"core-a","credential":{"kind":"api_key","api_key":"fake-0"}}]}}}`)
	cpa := t.TempDir()
	writeTestFile(t, filepath.Join(cpa, "config.yaml"), `extensions:
  pluxy/claude:
    accounts:
      - {id: core-a, credential: {kind: api_key, api_key: fake-1}}
`)
	c, err := Start(Options{ConfigPath: cfgPath, SafeMode: true})
	if err != nil {
		t.Fatal(err)
	}
	defer c.Stop()
	code, rep, body := importCall(t, c, "fake-mgmt-key", management.SetupImportRequest{Config: filepath.Join(cpa, "config.yaml")})
	if code != http.StatusOK {
		t.Fatalf("import: %d %s", code, body)
	}
	i := slices.IndexFunc(rep.NotBrought, func(r management.ImportRow) bool { return r.What == "extensions" })
	if i < 0 || !strings.Contains(rep.NotBrought[i].Why, "core already has an account core-a") {
		t.Errorf("the extensions block's row does not name the account core keeps: %s", body)
	}
	var have int
	for _, a := range c.Config().Accounts() {
		if a.ID == "core-a" {
			have++
		}
	}
	if have != 1 {
		t.Errorf("core has %d accounts named core-a, want 1", have)
	}
}

func TestSetupImportExtensionRowCountsOwnBlock(t *testing.T) {
	setTestHome(t)
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "config.json")
	writeTestFile(t, cfgPath, `{"listen":"127.0.0.1:0","client_keys":["fake-client-key-1"],"management_key":"fake-mgmt-key",
		"extensions":{"pluxy/claude":{"accounts":[{"id":"core-a","credential":{"kind":"api_key","api_key":"fake-0"}}]}}}`)
	cpa := t.TempDir()
	writeTestFile(t, filepath.Join(cpa, "config.yaml"), `extensions:
  pluxy/claude:
    accounts:
      - {id: core-a, credential: {kind: api_key, api_key: fake-1}}
claude-api-key:
  - {api-key: fake-claude-key}
`)
	c, err := Start(Options{ConfigPath: cfgPath, SafeMode: true})
	if err != nil {
		t.Fatal(err)
	}
	defer c.Stop()
	code, rep, body := importCall(t, c, "fake-mgmt-key", management.SetupImportRequest{Config: filepath.Join(cpa, "config.yaml")})
	if code != http.StatusOK {
		t.Fatalf("import: %d %s", code, body)
	}
	i := slices.IndexFunc(rep.NotBrought, func(r management.ImportRow) bool { return r.What == "extensions" })
	if i < 0 || !strings.Contains(rep.NotBrought[i].Why, "core already has an account core-a") {
		t.Errorf("the extensions row is not not_brought with the kept account: %s", body)
	}
	if j := slices.IndexFunc(rep.Brought, func(r management.ImportRow) bool { return r.What == "claude-api-key[0]" }); j < 0 {
		t.Errorf("the provider section's new account is not under brought: %s", body)
	}
	ids := map[string]bool{}
	for _, a := range c.Config().Accounts() {
		ids[a.ID] = true
	}
	if !ids["core-a"] || !ids["claude-api-key-1"] {
		t.Errorf("core has %v, want the kept and the new account", ids)
	}
}

func TestSetupImportRefusals(t *testing.T) {
	setTestHome(t)
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "config.json")
	writeTestFile(t, cfgPath, `{"listen":"127.0.0.1:0","client_keys":["fake-client-key-1"],"management_key":"fake-mgmt-key"}`)
	bad := filepath.Join(dir, "bad.yaml")
	writeTestFile(t, bad, "routing: {cooldown: {quota-response-mode: fake-secret-mode}}\nremote-management: {secret-key: fake-secret-mode}\n")
	c, err := Start(Options{ConfigPath: cfgPath, SafeMode: true})
	if err != nil {
		t.Fatal(err)
	}
	defer c.Stop()
	for _, cs := range []struct {
		req  management.SetupImportRequest
		code int
	}{
		{management.SetupImportRequest{Config: "config.yaml"}, http.StatusBadRequest},
		{management.SetupImportRequest{Config: filepath.Join(dir, "missing.yaml")}, http.StatusBadRequest},
		{management.SetupImportRequest{Config: bad, DryRun: true}, http.StatusUnprocessableEntity},
	} {
		code, _, body := importCall(t, c, "fake-mgmt-key", cs.req)
		if code != cs.code || strings.Contains(body, "fake-secret-mode") {
			t.Errorf("%+v: %d %s, want %d without the secret", cs.req, code, body, cs.code)
		}
	}
	missing := filepath.Join(dir, "missing.yaml")
	code, _, body := importCall(t, c, "fake-mgmt-key", management.SetupImportRequest{Config: missing})
	var reply management.ErrorBody
	if err := json.Unmarshal([]byte(body), &reply); err != nil || code != http.StatusBadRequest ||
		reply.Error.Code != "invalid_request" || reply.Error.Message != "there is no file at "+missing {
		t.Errorf("a missing config: %d %s, want 400 invalid_request: there is no file at %s", code, body, missing)
	}
}

func TestSetupImportRefusesYAMLCore(t *testing.T) {
	setTestHome(t)
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "config.yaml")
	const yamlCfg = "server:\n  host: 127.0.0.1\n  port: 8317\naccess:\n  api-keys: [fake-client-key-1]\nmanagement:\n  secret-key: fake-mgmt-key\n"
	writeTestFile(t, cfgPath, yamlCfg)
	cpa := t.TempDir()
	cpaCfg := filepath.Join(cpa, "config.yaml")
	writeTestFile(t, cpaCfg, "api-keys: [fake-cpa-client-key]\n")
	c, err := Start(Options{ConfigPath: cfgPath, SafeMode: true})
	if err != nil {
		t.Fatal(err)
	}
	defer c.Stop()
	started, err := os.ReadFile(cfgPath)
	if err != nil {
		t.Fatal(err)
	}

	code, rep, body := importCall(t, c, "fake-mgmt-key", management.SetupImportRequest{Config: cpaCfg, DryRun: true})
	if code != http.StatusOK || !rep.DryRun {
		t.Fatalf("dry run on yaml core: %d %s", code, body)
	}

	code, _, body = importCall(t, c, "fake-mgmt-key", management.SetupImportRequest{Config: cpaCfg})
	var reply management.ErrorBody
	const want = "pluxy runs on a config.yaml, which it already reads with CLIProxyAPI's key names; an import writes pluxy's JSON config (pluxy init writes one)"
	if err := json.Unmarshal([]byte(body), &reply); err != nil || code != http.StatusConflict ||
		reply.Error.Code != "conflict" || reply.Error.Message != want {
		t.Errorf("import on yaml core: %d %s, want 409 conflict %q", code, body, want)
	}
	if after, err := os.ReadFile(cfgPath); err != nil || string(after) != string(started) {
		t.Errorf("config.yaml changed after refused import: err=%v content=%q", err, after)
	}
}

func mapsEqual(a, b map[string]string) bool {
	if len(a) != len(b) {
		return false
	}
	for k, v := range a {
		if b[k] != v {
			return false
		}
	}
	return true
}

func getSetup(t *testing.T, c *Core, key string) (management.Setup, string) {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, "/v0/management/setup", nil)
	req.Header.Set("Authorization", "Bearer "+key)
	req.RemoteAddr = "127.0.0.1:12345"
	rec := httptest.NewRecorder()
	c.Management().ServeHTTP(rec, req)
	var s management.Setup
	if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &s) != nil {
		t.Fatalf("GET /setup: %d %s", rec.Code, rec.Body.String())
	}
	return s, rec.Body.String()
}

func scanSetup(t *testing.T, c *Core, key string) management.Setup {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost, "/v0/management/setup/scan", nil)
	req.Header.Set("Authorization", "Bearer "+key)
	req.RemoteAddr = "127.0.0.1:12345"
	rec := httptest.NewRecorder()
	c.Management().ServeHTTP(rec, req)
	if rec.Code != http.StatusOK && rec.Code != http.StatusAccepted {
		t.Fatalf("POST /setup/scan: %d %s", rec.Code, rec.Body.String())
	}
	for i := 0; i < 200; i++ {
		if s, _ := getSetup(t, c, key); !s.Scanning && s.ScannedAt != nil {
			return s
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatal("the scan did not end")
	return management.Setup{}
}

func TestSetupImportRecordsLastImport(t *testing.T) {
	const key = "fake-mgmt-key"
	home := setTestHome(t)
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "config.json")
	writeTestFile(t, cfgPath, `{"listen":"127.0.0.1:0","client_keys":["fake-client-key-1"],"management_key":"`+key+`"}`)
	cpa := filepath.Join(home, ".cli-proxy-api")
	writeTestFile(t, filepath.Join(cpa, "config.yaml"), "port: 8317\napi-keys: [fake-cpa-client-key]\nauth-dir: auths\ndebug: on\nclaude-api-key:\n  - {api-key: fake-claude-key}\n")
	writeTestFile(t, filepath.Join(cpa, "auths", "claude-a.json"), `{"type": "claude", "access_token": "fake-claude"}`)
	abs := filepath.Join(cpa, "config.yaml")

	start := func() *Core {
		c, err := Start(Options{ConfigPath: cfgPath, SafeMode: true})
		if err != nil {
			t.Fatal(err)
		}
		return c
	}
	row := func(s management.Setup) management.SetupImport {
		t.Helper()
		if len(s.Found.Imports) != 1 {
			t.Fatalf("imports = %+v, want one row", s.Found.Imports)
		}
		return s.Found.Imports[0]
	}
	c := start()
	s := scanSetup(t, c, key)
	if r := row(s); r.Config != "~/.cli-proxy-api/config.yaml" || r.LastImport != nil {
		t.Fatalf("row before any import = %+v", r)
	}

	if code, _, body := importCall(t, c, key, management.SetupImportRequest{Config: abs, DryRun: true}); code != http.StatusOK {
		t.Fatalf("dry run: %d %s", code, body)
	}
	if code, _, body := importCall(t, c, key, management.SetupImportRequest{Config: abs, AuthDir: "relative/auths"}); code != http.StatusBadRequest {
		t.Fatalf("refused import: %d %s", code, body)
	}
	if s, body := getSetup(t, c, key); row(s).LastImport != nil || strings.Contains(body, "last_import") {
		t.Fatalf("a dry run or a refused import left a record: %s", body)
	}

	before := time.Now().UTC().Add(-time.Second)
	code, rep, body := importCall(t, c, key, management.SetupImportRequest{Config: abs})
	if code != http.StatusOK || rep.DryRun {
		t.Fatalf("import: %d %s", code, body)
	}
	want := func(at time.Time) *management.SetupLastImport {
		return &management.SetupLastImport{At: at, Brought: len(rep.Brought), Changed: len(rep.Changed), NotBrought: len(rep.NotBrought)}
	}
	if len(rep.Brought) == 0 || len(rep.Changed) == 0 || len(rep.NotBrought) == 0 {
		t.Fatalf("the report should fill all three lists to tell the counts apart: %s", body)
	}
	check := func(label string, s management.Setup) {
		t.Helper()
		got := row(s).LastImport
		if got == nil {
			t.Fatalf("%s: no last_import on %+v", label, row(s))
		}
		if w := want(got.At); *got != *w {
			t.Errorf("%s: last_import = %+v, want %+v", label, *got, *w)
		}
		if got.At.Before(before) || got.At.After(time.Now().UTC().Add(time.Second)) || got.At.Location() != time.UTC {
			t.Errorf("%s: last_import.at = %v is not a UTC time of this import", label, got.At)
		}
	}
	s, body = getSetup(t, c, key)
	check("after the import", s)
	for _, leak := range []string{"fake-claude", "fake-cpa-client-key", `"claude-api-key"`} {
		if strings.Contains(body, leak) {
			t.Errorf("GET /setup holds %q", leak)
		}
	}
	disk, err := os.ReadFile(filepath.Join(StateDir(cfgPath), setupFileName))
	if err != nil {
		t.Fatal(err)
	}
	var kept struct {
		Found    struct{ Imports []map[string]any }
		Imported map[string]any
	}
	if err := json.Unmarshal(disk, &kept); err != nil {
		t.Fatal(err)
	}
	if len(kept.Imported) != 1 || len(kept.Found.Imports) != 1 {
		t.Fatalf("setup.json: %s", disk)
	}
	if _, ok := kept.Found.Imports[0]["last_import"]; ok {
		t.Errorf("setup.json keeps last_import in the scan's row: %s", disk)
	}

	s.Found.Imports[0].LastImport.Brought = 999
	c.setup.mu.Lock()
	for _, r := range c.setup.imported {
		if r.Brought == 999 {
			t.Errorf("a returned row shares memory with the kept record")
		}
	}
	c.setup.mu.Unlock()

	check("after a scan", scanSetup(t, c, key))

	c.Stop()
	c = start()
	defer c.Stop()
	s, _ = getSetup(t, c, key)
	check("after a restart", s)
}

func TestSetupImportRecordMatchesSpellings(t *testing.T) {
	const key = "fake-mgmt-key"
	home := setTestHome(t)
	cpa := filepath.Join(home, ".cli-proxy-api")
	writeTestFile(t, filepath.Join(cpa, "config.yaml"), "api-keys: [fake-cpa-client-key]\n")
	spellings := map[string]string{"tilde": "~/.cli-proxy-api/config.yaml", "dotdot": filepath.Join(cpa, "..", ".cli-proxy-api", "config.yaml")}
	link := filepath.Join(t.TempDir(), "link.yaml")
	if err := os.Symlink(filepath.Join(cpa, "config.yaml"), link); err == nil {
		spellings["symlink"] = link
	}
	for name, spelled := range spellings {
		t.Run(name, func(t *testing.T) {
			cfgPath := filepath.Join(t.TempDir(), "config.json")
			writeTestFile(t, cfgPath, `{"listen":"127.0.0.1:0","client_keys":["fake-client-key-1"],"management_key":"`+key+`"}`)
			c, err := Start(Options{ConfigPath: cfgPath, SafeMode: true})
			if err != nil {
				t.Fatal(err)
			}
			defer c.Stop()
			scanSetup(t, c, key)
			if code, _, body := importCall(t, c, key, management.SetupImportRequest{Config: spelled}); code != http.StatusOK {
				t.Fatalf("import: %d %s", code, body)
			}
			s, body := getSetup(t, c, key)
			if len(s.Found.Imports) != 1 || s.Found.Imports[0].LastImport == nil {
				t.Errorf("import of %q did not match the row: %s", spelled, body)
			}
		})
	}
}

func TestSetupStateWithoutImportedLoads(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state", setupFileName)
	writeTestFile(t, path, `{"format":0,"first_run":false,"found":{"clients":[],"sign_ins":[],"imports":[{"kind":"cliproxyapi","config":"~/.cli-proxy-api/config.yaml","auth_dir":"~","accounts":1}],"core":{"listen":"","reachable_from_network":false}}}`)
	m := newSetupManager(path, func() (string, bool) { return "", false }, true)
	defer m.stop()
	if _, _, _, f := m.snapshot(); len(f.Imports) != 1 || f.Imports[0].LastImport != nil {
		t.Errorf("imports = %+v", f.Imports)
	}
}

func TestSetupImportKeepsAChainNamedInAnotherCase(t *testing.T) {
	setTestHome(t)
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "config.json")
	writeTestFile(t, cfgPath, `{
		"listen": "127.0.0.1:0", "client_keys": ["fake-client-key-1"], "management_key": "fake-mgmt-key",
		"routing": {"chains": {"Claude-Sonnet-4": [{"model": "kept-step"}]}}}`)
	cpa := t.TempDir()
	writeTestFile(t, filepath.Join(cpa, "config.yaml"), `openai-compatibility:
  - name: compat
    base-url: https://compat.example.com/v1
    api-key-entries: [{api-key: fake-1}]
    models: [{name: claude-sonnet-4}]
claude-api-key:
  - api-key: fake-2
    models: [{name: claude-sonnet-4}]
`)
	c, err := Start(Options{ConfigPath: cfgPath, SafeMode: true})
	if err != nil {
		t.Fatal(err)
	}
	defer c.Stop()
	code, rep, body := importCall(t, c, "fake-mgmt-key", management.SetupImportRequest{Config: filepath.Join(cpa, "config.yaml")})
	if code != http.StatusOK {
		t.Fatalf("import: %d %s", code, body)
	}
	b, err := os.ReadFile(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	var got struct {
		Routing struct {
			Chains map[string][]struct {
				Model string `json:"model"`
			} `json:"chains"`
		} `json:"routing"`
	}
	if err := json.Unmarshal(b, &got); err != nil {
		t.Fatal(err)
	}
	if steps := got.Routing.Chains["Claude-Sonnet-4"]; len(got.Routing.Chains) != 1 || len(steps) != 1 || steps[0].Model != "kept-step" {
		t.Errorf("the import replaced core's chain named in another case: %s", b)
	}
	if !slices.ContainsFunc(rep.NotBrought, func(r management.ImportRow) bool { return r.What == "routing.chains.claude-sonnet-4" }) {
		t.Errorf("the kept chain is not reported: %s", body)
	}
}

func TestSetupImportDryRunRefusesANameTheConfigHolds(t *testing.T) {
	setTestHome(t)
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "config.json")
	writeTestFile(t, cfgPath, `{"listen":"127.0.0.1:0","client_keys":["fake-client-key-1"],"management_key":"fake-mgmt-key",
		"extensions":{"pluxy/claude":{"accounts":[{"id":"core-a","credential":{"kind":"api_key","api_key":"fake-0"}}]}}}`)
	c, err := Start(Options{ConfigPath: cfgPath, SafeMode: true})
	if err != nil {
		t.Fatal(err)
	}
	defer c.Stop()
	cpa := t.TempDir()
	for _, name := range []string{"CORE-A", c.state.PublicID("core-a"), c.state.PublicID("claude-api-key-1")} {
		writeTestFile(t, filepath.Join(cpa, "auths", name+".json"), `{"type": "claude", "access_token": "fake-`+name+`"}`)
	}
	cpaCfg := filepath.Join(cpa, "config.yaml")
	writeTestFile(t, cpaCfg, "auth-dir: auths\nclaude-api-key:\n  - {api-key: fake-cpa-claude-key}\n")
	for _, dry := range []bool{true, false} {
		code, rep, body := importCall(t, c, "fake-mgmt-key", management.SetupImportRequest{Config: cpaCfg, DryRun: dry})
		if code != http.StatusOK {
			t.Fatalf("import (dry run %v): %d %s", dry, code, body)
		}
		if i := slices.IndexFunc(rep.Brought, func(r management.ImportRow) bool { return r.What == "auth file" }); i >= 0 {
			t.Errorf("import (dry run %v) brings %s, whose name an account in the config holds: %s", dry, rep.Brought[i].Name, body)
		}
	}
}

func TestSetupImportDryRunRefusesANameTheStoreRefuses(t *testing.T) {
	setTestHome(t)
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "config.json")
	writeTestFile(t, cfgPath, `{"listen":"127.0.0.1:0","client_keys":["fake-client-key-1"],"management_key":"fake-mgmt-key"}`)
	c, err := Start(Options{ConfigPath: cfgPath, SafeMode: true})
	if err != nil {
		t.Fatal(err)
	}
	defer c.Stop()
	if _, err := c.creds.Create(cred.Record{ID: "work", Extension: "pluxy/claude", State: cred.StateActive,
		Credential: protocol.Credential{Kind: protocol.CredentialAPIKey, APIKey: "fake-k"}}); err != nil {
		t.Fatal(err)
	}
	cpa := t.TempDir()
	stored, planned, fresh := c.state.PublicID("work")+".json", c.state.PublicID("fresh")+".json", "fresh.json"
	for _, name := range []string{stored, planned, fresh} {
		writeTestFile(t, filepath.Join(cpa, "auths", name), `{"type": "claude", "access_token": "fake-`+name+`"}`)
	}
	cpaCfg := filepath.Join(cpa, "config.yaml")
	writeTestFile(t, cpaCfg, "auth-dir: auths\n")
	var reports []management.ImportReport
	for _, dry := range []bool{true, false} {
		code, rep, body := importCall(t, c, "fake-mgmt-key", management.SetupImportRequest{Config: cpaCfg, DryRun: dry})
		if code != http.StatusOK {
			t.Fatalf("import (dry run %v): %d %s", dry, code, body)
		}
		var brought, left []string
		for _, r := range rep.Brought {
			if r.What == "auth file" {
				brought = append(brought, r.Name)
			}
		}
		for _, r := range rep.NotBrought {
			if r.What == "auth file" {
				left = append(left, r.Name)
				if !strings.Contains(r.Why, "is another account's ID or public ID") {
					t.Errorf("import (dry run %v) leaves out %s because %q", dry, r.Name, r.Why)
				}
			}
		}
		if !slices.Equal(brought, []string{planned}) || !slices.Equal(left, []string{stored, fresh}) {
			t.Errorf("import (dry run %v) brings %v and leaves out %v, want %v and %v: %s", dry, brought, left, []string{planned}, []string{stored, fresh}, body)
		}
		reports = append(reports, rep)
	}
	if !reflect.DeepEqual(reports[0].NotBrought, reports[1].NotBrought) {
		t.Errorf("the dry run leaves out %+v, the import %+v", reports[0].NotBrought, reports[1].NotBrought)
	}
}
