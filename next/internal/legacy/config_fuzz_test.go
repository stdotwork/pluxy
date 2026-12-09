package legacy

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"

	"github.com/stdotwork/pluxy/next/internal/cred"
)

var translateSeeds = []string{
	"",
	"port: 8317\n",
	"- 1\n",
	"a: [\n",
	"management: {allow-remote: maybe}\n",
	"server:\n  tls: {enable: yes-please}\n",
	"routing: {cooldown: {quota-response-mode: stop}}",
	"routing: {retry: {max-retry-interval: 7.9}, cooldown: {transient-error-cooldown-seconds: \"30\"}}\nrequests: {nonstream-keepalive-interval: 9223372036854775}\n",
	"claude-api-key: [{api-key: 0123, api-key: 0124}]",
	"x-first: &first {base-url: 0x1F, prefix: first}\nx-second: &second {base-url: second, prefix: second, proxy-url: \"http://proxy.example:8080\"}\nclaude-api-key:\n  - <<: [*first, *second]\n    api-key: &k 0123\n    prefix: own\naccess: {api-keys: [*k]}\n",
	"a: &a [x, x, x]\nb: &b [*a, *a, *a]\nc: [*b, *b]\n",
	"api-keys:\n  claude:\n    - name: \"my key/1\"\n      keys: [{api-key: a}]\n    - name: \"my key/1\"\n      keys: [{api-key: b}]\n    - name: \"...\"\n      keys: [{api-key: c}]\n",
	"api-keys:\n  openai-compatibility:\n    - {name: n, base-url: \"https://a.example.com/v1\", keys: [{api-key: a}]}\n    - {name: N, base-url: \"https://b.example.com/v1\", keys: [{api-key: b}]}\n",
	"requests:\n  payload:\n    override:\n      - models: [{name: gpt-5.4-fast, protocol: codex}]\n        params: {service_tier: priority}\n    filter:\n      - models: [{name: \"gpt-*\", protocol: codex}]\n        params: ['tools.#(name==\"apply_patch\")']\n",
	"payload:\n  override:\n    - models: [{name: m, match: .inf}]\n      params: {p: 1}\n",
	"requests:\n  payload: [1]\n",
	"codex-api-key:\n  - {api-key: k, base-url: \"https://x.example/v1\", headers: {X-A: b, x-a: c}}\n",
	"api-keys: {vertex: [{name: v, keys: [{api-key: k, interactions: sometimes}]}]}",
	"access:\n  api-keys: [k]\nplugins:\n  enabled: true\n  configs:\n    lamplighter:\n      enabled: true\n",
	"management:\n  secret-key: \"$2a$10$abcdefghijklmnopqrstuuAbCdEfGhIjKlMnOpQrStUvWxYz01234\"\n",
}

func accountIDs(t *testing.T, config map[string]any) []string {
	t.Helper()
	b, err := json.Marshal(config)
	if err != nil {
		t.Fatalf("the translated config is not JSON: %v", err)
	}
	var doc struct {
		Extensions map[string]struct {
			Accounts []struct {
				ID string `json:"id"`
			} `json:"accounts"`
		} `json:"extensions"`
	}
	if err := json.Unmarshal(b, &doc); err != nil {
		t.Fatalf("the translated config has extensions in no known shape: %v\n%s", err, b)
	}
	var ids []string
	for _, e := range doc.Extensions {
		for _, a := range e.Accounts {
			ids = append(ids, a.ID)
		}
	}
	return ids
}

func summary(t *testing.T, r *Result) []byte {
	t.Helper()
	b, err := json.Marshal(struct {
		Config  map[string]any
		Notices []string
		AuthDir string
		Import  ImportOptions
		Old     string
		Keys    []string
		Acc     map[string]string
		Entries []Entry
	}{r.Config, r.Notices, r.AuthDir, r.Import, r.OldListen, r.ListenKeys, r.Accounts, r.Ledger.entries})
	if err != nil {
		t.Fatalf("result is not JSON: %v", err)
	}
	return b
}

func FuzzTranslate(f *testing.F) {
	for _, s := range translateSeeds {
		f.Add([]byte(s))
	}
	f.Add(example(f, false))
	f.Add(example(f, true))
	dir := f.TempDir()
	f.Fuzz(func(t *testing.T, data []byte) {
		res, err := Translate(data)
		again, err2 := Translate(data)
		if (err == nil) != (err2 == nil) || (err != nil && err.Error() != err2.Error()) {
			t.Fatalf("%q: two runs disagree: %v, %v", data, err, err2)
		}
		if err == nil {
			if a, b := summary(t, res), summary(t, again); !bytes.Equal(a, b) {
				t.Fatalf("%q: two runs differ:\n%s\n%s", data, a, b)
			}
			seen := map[string]bool{}
			for _, id := range accountIDs(t, res.Config) {
				if !cred.ValidID(id) || seen[strings.ToLower(id)] {
					t.Fatalf("%q: account ID %q is not valid or repeats another (compared without case)", data, id)
				}
				seen[strings.ToLower(id)] = true
			}
		}
		if _, ierr := ImportConfig(data, dir); err == nil && ierr != nil && strings.HasPrefix(ierr.Error(), "the import report") && !emptySectionGap(data, ierr) {
			t.Fatalf("%q: the import report leaves out or repeats a setting: %v", data, ierr)
		}
	})
}

var knownImportFailures = []string{
	"port: 8317\nserver:\n",
	"host: 0.0.0.0\nserver: {}\n",
	"tls: {enable: true}\nserver: null\n",
	"request-retry: 3\nrouting:\n",
}

func emptySectionGap(data []byte, err error) bool {
	var root map[string]any
	if yaml.Unmarshal(data, &root) != nil {
		return false
	}
	for k, v := range root {
		m, isMap := v.(map[string]any)
		if (v == nil || (isMap && len(m) == 0)) && strings.Contains(err.Error(), "does not account for config.yaml: "+k+":") {
			return true
		}
	}
	return false
}

func TestKnownImportFailures(t *testing.T) {
	for _, doc := range knownImportFailures {
		if _, err := Translate([]byte(doc)); err != nil {
			t.Fatalf("%q: Translate: %v", doc, err)
		}
		_, err := ImportConfig([]byte(doc), t.TempDir())
		if err == nil || !emptySectionGap([]byte(doc), err) {
			t.Errorf("%q: ImportConfig error = %v; an empty section next to its older keys now imports, so drop it from knownImportFailures and emptySectionGap", doc, err)
		}
	}
}

func FuzzAccountID(f *testing.F) {
	for _, s := range []string{"", "my key/1", "...", "._-x", strings.Repeat("n", 140), "a.", "é", "a\x00b", ".", "-", "A.b-c_d"} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		id := AccountID(s)
		if !cred.ValidID(id) || len(id) > maxAccountID {
			t.Fatalf("AccountID(%q) = %q, which the credential store does not take", s, id)
		}
		if again := AccountID(id); again != id {
			t.Fatalf("AccountID(%q) = %q, but AccountID of that is %q", s, id, again)
		}
	})
}
