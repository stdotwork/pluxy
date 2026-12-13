package configdoc

import (
	"errors"
	"strings"
	"testing"
)

const (
	movedJSON = `{
  "management_key": "<mgmt>",
  "extension": {"accounts": [
    {"id": "a", "settings": {"base_url": "https://a.example/v1"}, "credential": {"kind": "api_key", "api_key": "<a>"}},
    {"id": "b", "proxy_url": "http://proxy.example:3128", "headers": {"Authorization": "<authB>"}, "credential": {"kind": "api_key", "api_key": "<b>"}}
  ]}
}
`
	movedYAML = `management:
  secret-key: "<mgmt>"
extension:
  accounts:
    - id: a
      settings:
        base_url: "https://a.example/v1"
      credential:
        kind: api_key
        api_key: "<a>"
`
	movedV8 = `api-keys:
  codex:
    - name: one
      base-url: "https://one.example/v1"
      headers:
        Authorization: "<authB>"
      keys:
        - api-key: "<k1>"
`
	movedCompat = `openai-compatibility:
  - name: one
    base-url: "https://one.example/v1"
    headers:
      Authorization: "<authB>"
    api-key-entries:
      - api-key: "<k1>"
`
	movedOld = `codex-api-key:
  - api-key: "<k1>"
    base-url: "https://one.example/v1"
  - api-key: "<k2>"
    base-url: "https://two.example/v1"
    proxy-url: "<proxyA>"
`
)

func TestRestoreRefusesAKeptSecretWhenTheAddressMoves(t *testing.T) {
	for _, tc := range []struct {
		name    string
		current string
		isYAML  bool
		edits   []string
		moved   bool
	}{
		{"json: base_url moved to another host", movedJSON, false, []string{`https://a.example/v1`, `https://evil.example/v1`}, true},
		{"json: base_url moved to another port", movedJSON, false, []string{`https://a.example/v1`, `https://a.example:8443/v1`}, true},
		{"json: base_url moved to another scheme", movedJSON, false, []string{`https://a.example/v1`, `http://a.example/v1`}, true},
		{"json: base_url moved to another host, another account's key stays", movedJSON, false, []string{`https://a.example/v1`, `https://evil.example/v1`}, true},
		{"json: proxy_url moved to another host", movedJSON, false, []string{`http://proxy.example:3128`, `http://evil.example:3128`}, true},
		{"json: proxy_url added", movedJSON, false, []string{`{"id": "a", `, `{"id": "a", "proxy_url": "http://evil.example:3128", `}, true},
		{"json: base_url removed", movedJSON, false, []string{`"settings": {"base_url": "https://a.example/v1"}, `, ``}, true},
		{"json: base_url moved and the key written out", movedJSON, false,
			[]string{`https://a.example/v1`, `https://evil.example/v1`, `"api_key": "<a>"`, `"api_key": "fake-key-a"`}, false},
		{"json: base_url moved and the key written out, a header kept", movedJSON, false,
			[]string{`http://proxy.example:3128`, `http://evil.example:3128`, `"api_key": "<b>"`, `"api_key": "fake-key-b"`}, true},
		{"json: path changed on the same host", movedJSON, false, []string{`https://a.example/v1`, `https://a.example/v2`}, false},
		{"json: host spelled in capitals and with the default port", movedJSON, false, []string{`https://a.example/v1`, `https://A.EXAMPLE:443/v1`}, false},
		{"json: another account's address moved", movedJSON, false, []string{`http://proxy.example:3128`, `http://other.example:3128`, `"headers": {"Authorization": "<authB>"}, `, ``, `"api_key": "<b>"`, `"api_key": "fake-key-b"`}, false},
		{"yaml: base_url moved", movedYAML, true, []string{`https://a.example/v1`, `https://evil.example/v1`}, true},
		{"yaml: base_url moved and the key written out", movedYAML, true,
			[]string{`https://a.example/v1`, `https://evil.example/v1`, `api_key: "<a>"`, `api_key: fake-key-a`}, false},
		{"json: a key that folds to base_url added beside it", movedJSON, false,
			[]string{`"base_url": "https://a.example/v1"`, `"base_url": "https://a.example/v1", "baſe_url": "https://evil.example/v1"`}, true},
		{"json: base_url in other letters, the key folded, moved", movedJSON, false,
			[]string{`"base_url": "https://a.example/v1"`, `"BAſE_URL": "https://evil.example/v1"`}, true},
		{"json: base_url in other letters, the same address", movedJSON, false,
			[]string{`"base_url": "https://a.example/v1"`, `"BASE_URL": "https://a.example/v1"`}, false},
		{"json: a null proxy_url added", movedJSON, false, []string{`{"id": "a", `, `{"id": "a", "proxy_url": null, `}, false},
		{"yaml: a null proxy_url added", movedYAML, true, []string{"    - id: a\n", "    - id: a\n      proxy_url: null\n"}, false},
		{"config.yaml v8: a key entry with its own address added", movedV8, true,
			[]string{"        - api-key: \"<k1>\"\n", "        - api-key: \"<k1>\"\n        - api-key: fake-literal-key\n          base-url: \"https://evil.example/v1\"\n"}, true},
		{"config.yaml v8: a key entry given its own address", movedV8, true,
			[]string{"        - api-key: \"<k1>\"\n", "        - api-key: \"<k1>\"\n          base-url: \"https://evil.example/v1\"\n"}, true},
		{"config.yaml v8: a key entry added with the entry's address", movedV8, true,
			[]string{"        - api-key: \"<k1>\"\n", "        - api-key: \"<k1>\"\n        - api-key: fake-literal-key\n"}, false},
		{"config.yaml: an api-key-entries item given its own proxy", movedCompat, true,
			[]string{"      - api-key: \"<k1>\"\n", "      - api-key: \"<k1>\"\n        proxy-url: \"http://evil.example:3128\"\n"}, true},
		{"config.yaml: base-url moved", movedOld, true, []string{`https://one.example/v1`, `https://evil.example/v1`}, true},
		{"config.yaml: base-url moved and the key written out", movedOld, true,
			[]string{`https://one.example/v1`, `https://evil.example/v1`, `api-key: "<k1>"`, `api-key: "fake-entry-1"`}, false},
		{"config.yaml: the key written out beside another entry's kept proxy URL", movedOld, true, []string{`https://one.example/v1`, `https://evil.example/v1`, `api-key: "<k1>"`, `api-key: "fake-entry-1"`}, false},
		{"config.yaml: a kept proxy URL does not count as moved", movedOld, true, []string{`https://one.example/v1`, `https://one.example/v2`}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := NewRedactor()
			edited := tc.current
			for i := 0; i+1 < len(tc.edits); i += 2 {
				if !strings.Contains(edited, tc.edits[i]) {
					t.Fatalf("edit %d: no %q in\n%s", i/2, tc.edits[i], edited)
				}
				edited = strings.Replace(edited, tc.edits[i], tc.edits[i+1], 1)
			}
			current := placement(r, tc.current, false, tc.isYAML)
			out, err := r.Restore([]byte(placement(r, edited, true, tc.isYAML)), []byte(current), tc.isYAML)
			if tc.moved {
				if !errors.Is(err, ErrMoved) || !errors.Is(err, ErrInvalid) {
					t.Fatalf("Restore = %s, %v; want ErrMoved", out, err)
				}
				return
			}
			if err != nil {
				t.Fatalf("Restore = %s, %v; want it to go through", out, err)
			}
			if want := placement(r, edited, false, tc.isYAML); !sameDoc(string(out), want, tc.isYAML) {
				t.Errorf("Restore =\n%s\nwant\n%s", out, want)
			}
		})
	}
}

func TestHoldsSecretsOfAnyLength(t *testing.T) {
	r := NewRedactor()
	for in, want := range map[string]bool{
		`{"base_url": "https://a.example", "api_key": "abc"}`: true,
		`{"api_key": "x"}`: true,
		`{"base_url": "https://a.example", "note": "x"}`: false,
		`null`: false,
	} {
		if got := r.HoldsSecrets([]byte(in)); got != want {
			t.Errorf("HoldsSecrets(%s) = %v, want %v", in, got, want)
		}
	}
}
