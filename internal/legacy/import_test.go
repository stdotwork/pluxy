package legacy

import (
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"gopkg.in/yaml.v3"

	"github.com/stdotwork/pluxy/internal/cred"
	"github.com/stdotwork/pluxy/internal/testenv"
)

var sample = map[string]any{
	"config-version":          8,
	"server.host":             "10.9.8.7",
	"server.port":             8318,
	"access.api-keys":         []any{"fake-client-key"},
	"management.secret-key":   "fake-management-key",
	"management.allow-remote": true,
	"server.trusted-proxies":  []any{"10.0.0.1"},
	"server.tls":              map[string]any{"enable": true, "cert": "c.pem", "key": "k.pem"},

	"routing.strategy":                                  "fill-first",
	"routing.session-affinity":                          true,
	"routing.session-affinity-ttl":                      "2h",
	"routing.force-model-prefix":                        true,
	"routing.retry.max-retry-credentials":               2,
	"routing.retry.max-retry-interval":                  3,
	"routing.retry.request-retry":                       1,
	"routing.cooldown.disable-cooling":                  true,
	"routing.cooldown.transient-error-cooldown-seconds": 5,
	"routing.cooldown.quota-response-mode":              "usage-limit",

	"requests.proxy-url":                    "http://proxy.example.com:8080",
	"requests.nonstream-keepalive-interval": 30,
	"requests.payload":                      map[string]any{"default": []any{map[string]any{"models": []any{map[string]any{"name": "m"}}, "params": map[string]any{"a": 1}}}},

	"upstream.codex.disable-codex-cloaking": true,
	"upstream.codex.websocket-compression":  true,
	"upstream.codex.model-level-cooling":    true,
	"upstream.claude.model-level-cooling":   true,
	"upstream.xai.inject-x-search":          true,

	"oauth.auth-dir":        "/tmp/auths",
	"oauth.model-alias":     map[string]any{"codex": []any{map[string]any{"name": "gpt-5", "alias": "fast"}}},
	"oauth.excluded-models": map[string]any{"codex": []any{"gpt-4*"}},
	"oauth.providers.codex.signin-with-chatgpt-identifier": "me",

	"multimedia.disable-image-generation":          true,
	"observability.logs.logging-to-file":           true,
	"observability.logs.logs-max-total-size-mb":    10,
	"observability.logs.request-log":               true,
	"observability.logs.error-logs-max-files":      3,
	"observability.usage.usage-statistics-enabled": true,
	"observability.pprof.enable":                   true,
	"observability.pprof.addr":                     "127.0.0.1:9999",
}

var groupSample = map[string]any{
	"name": "g", "base-url": "https://upstream.example.com/v1", "priority": 1, "api-key": "fake-upstream-key",
	"weight": 2, "prefix": "p", "excluded-models": []any{"old-*"}, "headers": map[string]any{"X-Team": "a"},
	"proxy-url": "http://proxy.example.com:8080", "disable-cooling": true, "request-retry": 1,
	"websockets": true, "disable-codex-cloaking": true, "alpha-search": true, "interactions": true,
	"disabled": false, "rebuild-mid-system-message": true,
}

func ruleDoc(t *testing.T, skip string) tree {
	t.Helper()
	doc := tree{}
	groups := map[string]tree{}
	for _, f := range families {
		groups[f.v8] = tree{}
	}
	for _, path := range slices.Sorted(maps.Keys(rules)) {
		if path == skip {
			continue
		}
		r := rules[path]
		if rest, ok := strings.CutPrefix(path, "api-keys."); ok {
			section, field, _ := strings.Cut(rest, "[].")
			if field == "" {
				continue
			}
			v, typed := groupSample[strings.TrimSuffix(field, "[].name")]
			if !typed {
				v = "x"
			}
			targets := []string{section}
			if section == "*" {
				targets = slices.Collect(maps.Keys(groups))
			}
			for _, s := range targets {
				g := groups[s]
				if m, isModel := strings.CutPrefix(field, "models[]."); isModel {
					if m == "use-max-completion-tokens" && s == "openai-compatibility" && skip == "api-keys.openai-compatibility[].models[].use-max-completion-tokens" {
						continue
					}
					models, _ := g["models"].([]any)
					if len(models) == 0 {
						models = []any{tree{}}
						g["models"] = models
					}
					models[0].(tree)[m] = "x"
					if m == "use-max-completion-tokens" && s == "openai-compatibility" {
						models[0].(tree)[m] = true
					}
					switch m {
					case "name", "alias":
						models[0].(tree)[m] = "model-" + m
					case "force-mapping":
						models[0].(tree)[m] = true
					}
					continue
				}
				g[field] = v
			}
			continue
		}
		v, ok := sample[path]
		switch {
		case ok:
		case r.status == supported && !rulesBelow(path):
			t.Fatalf("no sample value for the supported setting %s: add one", path)
		case rulesBelow(path):
			v = tree{"zz-not-a-key": "x"}
		default:
			v = "x"
		}
		if _, has := get(doc, path); has {
			if m, isMap := v.(tree); isMap {
				cur, _ := get(doc, path)
				set(doc, path, merge(cur, m))
			}
			continue
		}
		set(doc, path, v)
	}
	keys := tree{}
	for s, g := range groups {
		if s == "meta" {
			keys[s] = []any{tree{"api-key": "fake-meta-key"}}
			continue
		}
		key := tree{}
		for _, field := range []string{"api-key", "weight"} {
			if v, ok := g[field]; ok {
				key[field] = v
				delete(g, field)
			}
		}
		g["keys"] = []any{key}
		keys[s] = []any{g}
	}
	doc["api-keys"] = keys
	return doc
}

var noConfigEffect = map[string]string{
	"oauth.auth-dir": "it names the folder of accounts to read: the folder's accounts are imported, and core keeps no folder",
	"oauth.providers.codex.signin-with-chatgpt-identifier": "it applies to accounts added by a sign-in: the import's account options carry it, not core's config",
	"upstream.codex.disable-codex-cloaking":                "it applies to accounts added by a sign-in: the import's account options carry it, not core's config",
	"upstream.codex.websocket-compression":                 "compression is always on, so true asks for nothing",
	"api-keys.openai-compatibility[].disabled":             "false is the default: the group's keys are imported either way",
}

func importDoc(t *testing.T, dir string, doc tree) *Result {
	t.Helper()
	b, err := yaml.Marshal(doc)
	if err != nil {
		t.Fatal(err)
	}
	res, err := ImportConfig(b, dir)
	if err != nil {
		t.Fatalf("ImportConfig: %v\n%s", err, b)
	}
	return res
}

func TestImportReportCoversEveryRule(t *testing.T) {
	dir := t.TempDir()
	base := importDoc(t, dir, ruleDoc(t, ""))
	lists, err := base.Ledger.Report()
	if err != nil {
		t.Fatal(err)
	}
	var whats []string
	for _, rows := range [][]Row{lists.Brought, lists.Changed, lists.NotBrought} {
		for _, r := range rows {
			whats = append(whats, r.What)
		}
	}
	for path := range rules {
		if strings.HasPrefix(path, "api-keys.") {
			continue
		}
		if !slices.ContainsFunc(whats, func(w string) bool { return w == path || strings.HasPrefix(w, path+".") }) {
			t.Errorf("no row names %s", path)
		}
	}
	for _, f := range families {
		if !slices.Contains(whats, "api-keys."+f.v8+"[0]") {
			t.Errorf("no row names api-keys.%s[0]", f.v8)
		}
	}
	var whys string
	for _, rows := range [][]Row{lists.Brought, lists.Changed, lists.NotBrought} {
		for _, r := range rows {
			whys += r.Why + "\n"
		}
	}
	for path, r := range rules {
		_, field, ok := strings.Cut(path, "[].")
		if !ok || r.status == supported {
			continue
		}
		if !strings.Contains(whys, strings.ReplaceAll(strings.TrimPrefix(field, "models[]."), "[]", "")) {
			t.Errorf("no row says %s is not brought", path)
		}
	}
	for path, r := range rules {
		if r.status == supported || r.note == "" || !strings.HasPrefix(path, "api-keys.") || strings.Contains(path, "[].") {
			continue
		}
		section := strings.TrimPrefix(path, "api-keys.")
		if !slices.ContainsFunc(whats, func(w string) bool { return strings.HasPrefix(w, "api-keys."+section+"[") }) {
			t.Errorf("no row names an entry of %s", path)
		}
	}
	for _, path := range slices.Sorted(maps.Keys(rules)) {
		if rules[path].status != supported {
			continue
		}
		if !strings.HasPrefix(path, "api-keys.") {
			named := func(rows []Row) bool {
				return slices.ContainsFunc(rows, func(r Row) bool { return r.What == path || strings.HasPrefix(r.What, path+".") })
			}
			if !named(lists.Brought) && !named(lists.Changed) {
				continue
			}
		}
		if why, ok := noConfigEffect[path]; ok {
			if why == "" {
				t.Errorf("%s is exempt from reaching the config without a reason", path)
			}
			continue
		}
		if got := importDoc(t, dir, ruleDoc(t, path)); reflect.DeepEqual(got.Config, base.Config) {
			t.Errorf("leaving %s out of the file does not change the config the import writes: nothing brings the setting", path)
		}
	}
}

func TestImportReportCoversOlderSpellings(t *testing.T) {
	for _, m := range moves {
		v, ok := sample[m[1]]
		if !ok {
			v = "x"
			if rulesBelow(m[1]) || slices.ContainsFunc(readPaths, func(p string) bool { return strings.HasPrefix(p, m[1]+".") }) {
				v = tree{"zz-not-a-key": "x"}
			}
		}
		doc := tree{}
		set(doc, m[0], v)
		b, _ := yaml.Marshal(doc)
		res, err := ImportConfig(b, t.TempDir())
		if err != nil {
			t.Errorf("%s: %v", m[0], err)
			continue
		}
		lists, _ := res.Ledger.Report()
		found := false
		for _, rows := range [][]Row{lists.Brought, lists.Changed, lists.NotBrought} {
			for _, r := range rows {
				found = found || r.What == m[0] || strings.HasPrefix(r.What, m[0]+".")
			}
		}
		if !found {
			t.Errorf("%s: no row names it by its spelling in the file: %+v", m[0], lists)
		}
	}
}

func TestImportOlderKeysBesideEmptySections(t *testing.T) {
	for _, tc := range []struct{ old, section, path string }{
		{"port: 8317", "server:", "server"},
		{"host: 0.0.0.0", "server: {}", "server"},
		{"tls: {enable: true}", "server: null", "server"},
		{"request-retry: 3", "routing:", "routing"},
		{"request-retry: 3", "routing: {retry: {}}", "routing.retry"},
		{"host: localhost\nport: 9100", "server: {}", "server"},
		{"remote-management: {allow-remote: true}", "management: {}", "management"},
		{"api-keys: [example]", "access: {}", "access"},
		{"claude-api-key: []", "api-keys: {}", "api-keys"},
	} {
		t.Run(tc.section+" "+tc.old, func(t *testing.T) {
			res := importYAML(t, tc.old+"\n"+tc.section)
			if row, list := rowOf(t, res, tc.path); list != NotBrought || !strings.Contains(row.Why, "empty") {
				t.Errorf("%s: %d %+v", tc.path, list, row)
			}
			if want := importYAML(t, tc.old).Config; !reflect.DeepEqual(res.Config, want) {
				t.Errorf("with empty section: %v, without: %v", res.Config, want)
			}
		})
	}
}

func TestImportAliasReportOrder(t *testing.T) {
	doc := `oauth: {model-alias: {codex: [{name: sample, alias: fast, zzz: 1, aaa: 2}]}}`
	res := importYAML(t, doc)
	row, _ := rowOf(t, res, "oauth.model-alias.codex")
	if !strings.HasPrefix(row.Why, "aaa not brought") || !strings.Contains(row.Why, "zzz not brought") {
		t.Errorf("alias explanation: %s", row.Why)
	}
	want := string(summary(t, res))
	for range 32 {
		if got := string(summary(t, importYAML(t, doc))); got != want {
			t.Fatalf("two alias imports differ:\n%s\n%s", want, got)
		}
	}
}

func TestImportBothSpellings(t *testing.T) {
	res := importYAML(t, "port: 8000\nserver: {port: 8001}\n")
	if row, list := rowOf(t, res, "port"); list != NotBrought || !strings.Contains(row.Why, "server.port") {
		t.Errorf("port: %d %+v", list, row)
	}
	if _, list := rowOf(t, res, "server.port"); list != Brought {
		t.Errorf("server.port: list %d", list)
	}
	if res.Config["listen"] != "127.0.0.1:8001" {
		t.Errorf("listen %v", res.Config["listen"])
	}
}

func TestLedgerCheck(t *testing.T) {
	l := &Ledger{}
	l.Expect(ConfigItem("a"))
	l.Expect(ConfigItem("b"))
	l.Add(Brought, ConfigItem("a"), Row{What: "a"})
	if err := l.Check(); err == nil || !strings.Contains(err.Error(), "config.yaml: b") {
		t.Errorf("an item in no list: %v", err)
	}
	l.Add(NotBrought, ConfigItem("b"), Row{What: "b"})
	if err := l.Check(); err != nil {
		t.Errorf("every item once: %v", err)
	}
	l.Add(Changed, ConfigItem("a"), Row{What: "a"})
	if err := l.Check(); err == nil || !strings.Contains(err.Error(), "config.yaml: a") {
		t.Errorf("an item in two lists: %v", err)
	}
}

func TestImportRowsThatWriteNothing(t *testing.T) {
	res := importYAML(t, "server: {tls: {cert: c.pem, key: k.pem}}\n")
	for _, k := range []string{"server.tls.cert", "server.tls.key"} {
		if row, list := rowOf(t, res, k); list != NotBrought || !strings.Contains(row.Why, "server.tls.enable") {
			t.Errorf("%s: %d %+v", k, list, row)
		}
	}
	if res.Config["tls"] != nil {
		t.Errorf("tls %v", res.Config["tls"])
	}
	res = importYAML(t, "api-keys: []\n")
	if row, list := rowOf(t, res, "api-keys"); list != NotBrought || !strings.Contains(row.Why, "no client keys") {
		t.Errorf("api-keys: []: %d %+v", list, row)
	}
	if _, ok := res.Config["client_keys"]; ok {
		t.Errorf("api-keys: [] wrote %v", res.Config["client_keys"])
	}
	res = importYAML(t, "api-keys: {claude: [{name: a}]}\n")
	if row, list := rowOf(t, res, "api-keys.claude[0]"); list != NotBrought || !strings.Contains(row.Why, "no keys") {
		t.Errorf("a group with no keys: %d %+v", list, row)
	}
}

func importYAML(t *testing.T, doc string) *Result {
	t.Helper()
	res, err := ImportConfig([]byte(doc), t.TempDir())
	if err != nil {
		t.Fatalf("ImportConfig: %v", err)
	}
	return res
}

func rowOf(t *testing.T, res *Result, path string) (Row, int) {
	t.Helper()
	for _, e := range res.Ledger.entries {
		if e.Item == ConfigItem(path) || e.Item == "" && e.Row.What == path {
			return e.Row, e.List
		}
	}
	t.Fatalf("no row for %s", path)
	return Row{}, -1
}

func TestImportNoHostIsLoopback(t *testing.T) {
	for _, doc := range []string{"port: 8317\n", "server: {host: \"\", port: 8317}\n"} {
		res := importYAML(t, doc)
		if res.Config["listen"] != "127.0.0.1:8317" {
			t.Errorf("%q: listen %v, want 127.0.0.1:8317", doc, res.Config["listen"])
		}
		row, list := rowOf(t, res, "server.host")
		if list != Changed || row.To != "127.0.0.1" || !strings.Contains(row.From, "every interface") ||
			!strings.Contains(row.KeepWith, `"listen": "0.0.0.0:8317"`) {
			t.Errorf("%q: server.host row %d %+v", doc, list, row)
		}
	}
	if res := importYAML(t, "host: 0.0.0.0\nport: 9000\n"); res.Config["listen"] != "0.0.0.0:9000" {
		t.Errorf("listen %v", res.Config["listen"])
	}
	if r, err := Translate([]byte("port: 8317\n")); err != nil || r.Config["listen"] != ":8317" {
		t.Errorf("Translate: %v %v", r.Config["listen"], err)
	}
}

func TestYAML11Booleans(t *testing.T) {
	r, err := Translate([]byte(`
management: {secret-key: fake-management-key, allow-remote: yes}
routing: {session-affinity: on, force-model-prefix: "off"}
observability: {logs: {request-log: Yes, logging-to-file: no}}
server: {tls: {enable: off, cert: c.pem}}
`))
	if err != nil {
		t.Fatal(err)
	}
	if r.Config["management_allow_remote"] != true {
		t.Errorf("allow-remote: yes: %v", r.Config["management_allow_remote"])
	}
	routing := r.Config["routing"].(map[string]any)
	if _, on := routing["session_affinity"].(map[string]any)["ttl_ms"]; !on || routing["force_model_prefix"] != nil {
		t.Errorf("routing %v", routing)
	}
	if logs := r.Config["logs"].(tree); logs["request_log"] != true || logs["to_file"] != nil {
		t.Errorf("logs %v", logs)
	}
	if r.Config["tls"] != nil {
		t.Errorf("tls enable: off: %v", r.Config["tls"])
	}
	if _, err := Translate([]byte("management: {allow-remote: maybe}\n")); err == nil {
		t.Error("allow-remote: maybe was read as true or false")
	}
}

func TestImportKeepsManagementKey(t *testing.T) {
	const hashed = "remote-management: {secret-key: \"$2a$10$abcdefghijklmnopqrstuuAbCdEfGhIjKlMnOpQrStUvWxYz01234\"}\n"
	const plain = "management: {secret-key: fake-management-key}\n"
	for _, tc := range []struct{ name, doc, item string }{
		{"plain", plain, "management.secret-key"},
		{"bcrypt", hashed, "remote-management.secret-key"},
	} {
		res := importYAML(t, tc.doc)
		if got, ok := res.Config["management_key"]; ok {
			t.Errorf("%s: the import wrote management_key %v", tc.name, got)
		}
		row, list := rowOf(t, res, tc.item)
		if list != NotBrought || !strings.Contains(row.Why, "pluxy keeps its own management key") ||
			!strings.Contains(row.Why, "POST /v0/management/management-key/rotate") {
			t.Errorf("%s: row %d %+v", tc.name, list, row)
		}
	}
	if r, err := Translate([]byte(plain)); err != nil || r.Config["management_key"] != "fake-management-key" {
		t.Errorf("Translate plain: %v %v", r.Config["management_key"], err)
	}
	if r, err := Translate([]byte(hashed)); err != nil || r.Config["management_key"] != "$2a$10$abcdefghijklmnopqrstuuAbCdEfGhIjKlMnOpQrStUvWxYz01234" {
		t.Errorf("Translate bcrypt: %v %v", r.Config["management_key"], err)
	}
}

func TestImportDisableControlPanelReason(t *testing.T) {
	const want = "the panel is always served, and signing in takes the management key"
	res := importYAML(t, "management: {disable-control-panel: true}\n")
	row, list := rowOf(t, res, "management.disable-control-panel")
	if list != NotBrought || row.Why != want {
		t.Errorf("true: list=%d row=%+v, want NotBrought with Why %q", list, row, want)
	}
	if !slices.ContainsFunc(res.Notices, func(n string) bool {
		return strings.Contains(n, "management.disable-control-panel ("+want+")")
	}) {
		t.Errorf("notices = %v, want disable-control-panel reason %q", res.Notices, want)
	}
	off := importYAML(t, "management: {disable-control-panel: false}\n")
	offRow, offList := rowOf(t, off, "management.disable-control-panel")
	if offList != NotBrought || offRow.Why != want+"; it is off, empty or at CLIProxyAPI's default here, so nothing is lost" {
		t.Errorf("false: list=%d row=%+v, want NotBrought with CLIProxyAPI default suffix", offList, offRow)
	}
}

func TestImportGroupRows(t *testing.T) {
	res := importYAML(t, `
claude-api-key:
  - {api-key: fake-1, cloak: {mode: always}}
  - {api-key: fake-2}
codex-api-key:
  - {api-key: fake-3}
openai-compatibility:
  - {name: off, base-url: "https://x.example.com", disabled: true, api-key-entries: [{api-key: fake-4}]}
`)
	if row, list := rowOf(t, res, "claude-api-key[0]"); list != Changed || !strings.Contains(row.Why, "cloak not brought") || !strings.Contains(row.As, "pluxy/claude account claude-api-key-1") {
		t.Errorf("claude[0]: %d %+v", list, row)
	}
	if row, list := rowOf(t, res, "claude-api-key[1]"); list != Brought || row.As != "pluxy/claude account claude-api-key-2" {
		t.Errorf("claude[1]: %d %+v", list, row)
	}
	if row, list := rowOf(t, res, "codex-api-key[0]"); list != NotBrought || row.Why != "keys[0] has no base-url: CLIProxyAPI drops a Codex API key without one too" {
		t.Errorf("codex[0]: %d %+v", list, row)
	}
	if row, list := rowOf(t, res, "openai-compatibility[0]"); list != NotBrought || row.Why != "disabled: true, so CLIProxyAPI did not use it either" {
		t.Errorf("compat[0]: %d %+v", list, row)
	}
	if res.Accounts["claude-api-key-2"] != ConfigItem("claude-api-key[1]") {
		t.Errorf("accounts %v", res.Accounts)
	}
}

func TestAuthFolderRows(t *testing.T) {
	expired := time.Now().Add(240 * time.Hour).UTC().Format(time.RFC3339)
	dir := writeFiles(t, map[string]any{
		"codex-a.json":       map[string]any{"type": "codex", "access_token": "fake-1", "refresh_token": "fake-2", "expired": expired},
		"codex-siwc.json":    map[string]any{"type": "codex", "siwc": map[string]any{"access_token": "fake-siwc"}},
		"claude-a.json":      map[string]any{"type": "claude", "access_token": "fake-3", "headers": map[string]any{"X-S": "$CPA-SESSION-ID"}},
		"kimi-a.json":        map[string]any{"type": "kimi", "access_token": "fake-4"},
		"kimi-ai.json":       map[string]any{"type": "kimi-ai", "access_token": "fake-5"},
		"vertex-a.json":      map[string]any{"type": "vertex", "service_account": map[string]any{"client_email": "a@b.c", "private_key": "fake-key"}},
		"xai-a.json":         map[string]any{"type": "xai", "access_token": "fake-6"},
		"meta-a.json":        map[string]any{"type": "meta", "api_key": "fake-7"},
		"devin-a.json":       map[string]any{"type": "devin", "session_token": "fake-8"},
		"antigravity-a.json": map[string]any{"type": "antigravity", "access_token": "fake-9"},
		"gemini-a.json":      map[string]any{"type": "gemini", "access_token": "fake-10"},
		"notype.json":        map[string]any{"access_token": "fake-11"},
		"qwen-a.json":        map[string]any{"type": "qwen", "access_token": "fake-12"},
		"empty-claude.json":  map[string]any{"type": "claude"},
	})
	for name, b := range map[string]string{"broken.json": "{", "notes.txt": "hi"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(b), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Mkdir(filepath.Join(dir, "backup.json"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "backup.json", "claude-old.json"), []byte(`{"type": "claude", "access_token": "fake-old"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	locked := filepath.Join(dir, "locked")
	if err := os.Mkdir(locked, 0o000); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chmod(locked, 0o700) })
	entries := 21
	if _, err := os.ReadDir(locked); err == nil {
		os.Remove(locked)
		entries--
	}
	elsewhere := t.TempDir()
	if err := os.WriteFile(filepath.Join(elsewhere, "claude-linked"), []byte(`{"type": "claude", "access_token": "fake-linked"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	for link, to := range map[string]string{
		"claude-linked.json": filepath.Join(elsewhere, "claude-linked"),
		"folder.json":        elsewhere,
		"gone.json":          filepath.Join(elsewhere, "gone"),
	} {
		testenv.Symlink(t, to, filepath.Join(dir, link))
	}
	a, err := ReadAuthFolder(dir, DefaultImportOptions, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	imported, taken, err := Import(fakeStore{}, nil, a.Files, func(string) bool { return false })
	if err != nil {
		t.Fatal(err)
	}
	if len(imported) != len(a.Files) || len(taken) != 0 {
		t.Fatalf("Import added %d of %d files, %d taken", len(imported), len(a.Files), len(taken))
	}
	led := a.Ledger(imported, taken)
	lists, err := led.Report()
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]string{}
	for list, rows := range [][]Row{lists.Brought, lists.Changed, lists.NotBrought} {
		for _, r := range rows {
			if _, dup := got[r.Name]; dup {
				t.Errorf("%s has two rows", r.Name)
			}
			got[r.Name] = fmt.Sprint(list) + " " + r.As + " | " + r.Why
		}
	}
	wants := map[string]string{
		"codex-a.json":       "0 pluxy/codex account codex-a",
		"codex-siwc.json":    "1 pluxy/codex account codex-siwc-siwc | it holds no token",
		"claude-a.json":      "1 pluxy/claude account claude-a | headers.X-S",
		"kimi-a.json":        "0 pluxy/kimi",
		"kimi-ai.json":       "0 pluxy/kimi",
		"vertex-a.json":      "0 pluxy/gemini",
		"xai-a.json":         "0 pluxy/xai",
		"meta-a.json":        "0 pluxy/meta",
		"devin-a.json":       "0 pluxy/devin",
		"antigravity-a.json": "0 pluxy/antigravity account antigravity-a",
		"gemini-a.json":      "2  | type gemini is not supported (CLIProxyAPI does not load it either)",
		"notype.json":        "2  | it names no type (CLIProxyAPI does not load it either)",
		"qwen-a.json":        "2  | its type is not one the import takes",
		"empty-claude.json":  "2  | it holds no token",
		"broken.json":        "2  | not a JSON object",
		"notes.txt":          "2  | CLIProxyAPI reads only the .json files of its auth folder",
		filepath.Join("backup.json", "claude-old.json"): "0 pluxy/claude account backup.json-claude-old",
		"claude-linked.json":                            "0 pluxy/claude account claude-linked",
		"folder.json":                                   "2  | a link to a folder, which CLIProxyAPI does not read",
		"gone.json":                                     "2  | a link to a file that is not there",
	}
	if entries == 21 {
		wants["locked"] = "2  | it could not be read"
	}
	for name, want := range wants {
		if !strings.HasPrefix(got[name], want) && !strings.Contains(got[name], want) {
			t.Errorf("%s: %q, want %q", name, got[name], want)
		}
	}
	if len(got) != len(a.Entries) || len(a.Entries) != entries {
		t.Errorf("%d rows for %d entries", len(got), len(a.Entries))
	}
	imported, taken, err = Import(fakeStore{}, nil, a.Files, func(id string) bool { return id == "xai-a" })
	if err != nil {
		t.Fatal(err)
	}
	lists, err = a.Ledger(imported, taken).Report()
	if err != nil {
		t.Fatal(err)
	}
	if !slices.ContainsFunc(lists.NotBrought, func(r Row) bool {
		return r.Name == "xai-a.json" && strings.Contains(r.Why, "config already has")
	}) {
		t.Errorf("xai-a.json not named as taken: %+v", lists.NotBrought)
	}
}

type fakeStore struct{}

func (fakeStore) Create(r cred.Record) (cred.Record, error) { return r, nil }

func TestImportMessagesUseCLIProxyAPI(t *testing.T) {
	res := importYAML(t, `
host: "127.0.0.1"
server:
  host: "127.0.0.1"
routing:
  strategy: mystery
codex-api-key:
  - {api-key: old-codex, base-url: "https://old.example.com"}
api-keys:
  codex:
    - {name: bare, keys: [{api-key: fake-codex}]}
  claude:
    - name: twice
      keys: [{api-key: fake-claude}]
      models:
        - {name: c-a, alias: same}
        - {name: c-b, alias: same}
  openai-compatibility:
    - name: pool
      base-url: "https://pool.example.com/v1"
      keys: [{api-key: fake-pool}]
      models:
        - {name: m-a, alias: shared, force-mapping: true}
        - {name: m-b, alias: shared}
      excluded-models: [m-x]
    - name: renamed
      base-url: "https://renamed.example.com/v1"
      keys: [{api-key: fake-renamed}]
      models:
        - {name: m-c, alias: c, force-mapping: true}
oauth:
  model-alias:
    codex: [{name: a, alias: b, force-mapping: true}]
    qwen: [{name: a, alias: b}]
  excluded-models:
    qwen: [a]
totally-unknown-key: 1
`)
	if row, list := rowOf(t, res, "host"); list != NotBrought || row.Why != "the file sets server.host too, and CLIProxyAPI reads that one" {
		t.Errorf("host: %d %+v", list, row)
	}
	if row, list := rowOf(t, res, "routing.strategy"); list != Changed || row.To != "soonest-reset" || row.Why != "CLIProxyAPI does not know the name either, and takes turns (round-robin); pluxy uses its default" {
		t.Errorf("routing.strategy: %d %+v", list, row)
	}
	if row, list := rowOf(t, res, "codex-api-key[0]"); list != NotBrought || row.Why != "the file sets api-keys.codex too, and CLIProxyAPI reads that one" {
		t.Errorf("codex-api-key[0]: %d %+v", list, row)
	}
	if row, list := rowOf(t, res, "oauth.model-alias.qwen"); list != NotBrought || row.Why != "no pluxy extension serves CLIProxyAPI's qwen accounts" {
		t.Errorf("oauth.model-alias.qwen: %d %+v", list, row)
	}
	if row, list := rowOf(t, res, "oauth.excluded-models.qwen"); list != NotBrought || row.Why != "no pluxy extension serves CLIProxyAPI's qwen accounts" {
		t.Errorf("oauth.excluded-models.qwen: %d %+v", list, row)
	}
	if row, list := rowOf(t, res, "totally-unknown-key"); list != NotBrought || row.Why != "not a key CLIProxyAPI or pluxy reads" {
		t.Errorf("totally-unknown-key: %d %+v", list, row)
	}
	if row, list := rowOf(t, res, "api-keys.openai-compatibility[0]"); list != Changed || row.Why != "excluded-models not brought (it did nothing in CLIProxyAPI either)" ||
		!strings.HasSuffix(row.As, ", model pool shared (2 models)") {
		t.Errorf("openai-compatibility[0], a pool with force-mapping: %d %+v", list, row)
	}
	if row, list := rowOf(t, res, "api-keys.claude[0]"); list != Changed || row.Why != `"c-b" under the name "same" left out: CLIProxyAPI serves a repeated name from its first entry ("c-a") here, and pools models only under openai-compatibility` {
		t.Errorf("claude[0], a repeated name: %d %+v", list, row)
	}
	if row, list := rowOf(t, res, "api-keys.openai-compatibility[1]"); list != Brought || row.Why != "" {
		t.Errorf("api-keys.openai-compatibility[1] with force-mapping: %d %+v, want brought whole", list, row)
	}
	if row, list := rowOf(t, res, "oauth.model-alias.codex"); list != Changed || row.Why != alsoAPIKeys || !strings.HasSuffix(row.As, "for every account") {
		t.Errorf("oauth.model-alias.codex: %d %+v, want it changed to every account, saying API keys get it too", list, row)
	}
	allNotices := strings.Join(res.Notices, "\n")
	for _, want := range []string{
		"dropped, as CLIProxyAPI drops a Codex API key without one",
		`the alias "shared" lists 2 upstream models, which CLIProxyAPI rotates over as a pool; pluxy brings them as a model pool on the account`,
		`api-keys.claude key twice: models: "c-b" under the name "same" left out`,
		"oauth.model-alias.qwen: no pluxy extension serves CLIProxyAPI's qwen accounts; ignored",
		"oauth.excluded-models.qwen: no pluxy extension serves CLIProxyAPI's qwen accounts; ignored",
	} {
		if !strings.Contains(allNotices, want) {
			t.Errorf("notices lack %q:\n%s", want, allNotices)
		}
	}
	if strings.Contains(allNotices, "today's") {
		t.Errorf("notices still say today's:\n%s", allNotices)
	}

	dupKeys := importYAML(t, "api-keys: [old-key]\naccess:\n  api-keys: [new-key]\n")
	if row, list := rowOf(t, dupKeys, "api-keys"); list != NotBrought || row.Why != "the file sets access.api-keys too, and CLIProxyAPI reads that one" {
		t.Errorf("api-keys: %d %+v", list, row)
	}
}

func TestImportedClaudeSetupTokenIsASignIn(t *testing.T) {
	res := importYAML(t, `
claude-api-key:
  - {api-key: " sk-ant-oat01-fake "}
  - {api-key: sk-ant-api03-fake}
  - {api-key: gw-sk-ant-oat01-fake}
`)
	accounts := asJSON(t, res.Config["extensions"]).(map[string]any)[Claude].(map[string]any)["accounts"].([]any)
	var creds []any
	for _, a := range accounts {
		creds = append(creds, a.(map[string]any)["credential"])
	}
	want := []any{
		map[string]any{"kind": "oauth", "access_token": "sk-ant-oat01-fake"},
		map[string]any{"kind": "api_key", "api_key": "sk-ant-api03-fake"},
		map[string]any{"kind": "api_key", "api_key": "gw-sk-ant-oat01-fake"},
	}
	if !reflect.DeepEqual(creds, want) {
		t.Errorf("credentials = %v, want the setup token as a sign-in and the key as an API key", creds)
	}
}

func TestImportedRoundRobinShowsPluxysDefault(t *testing.T) {
	res := importYAML(t, "routing: {strategy: round-robin}\n")
	if row, list := rowOf(t, res, "routing.strategy"); list != Changed || row.From != "round-robin" || row.To != "soonest-reset" {
		t.Errorf("routing.strategy: %d %+v, want changed from round-robin to soonest-reset", list, row)
	}
	if r, ok := res.Config["routing"].(map[string]any); ok && r["strategy"] != nil {
		t.Errorf("routing.strategy written as %v, want it left to pluxy's default", r["strategy"])
	}
}
