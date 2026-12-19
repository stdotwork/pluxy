package configdoc

import (
	"fmt"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestRedactConfigAccountSettings(t *testing.T) {
	for _, tc := range []struct {
		name, src string
		isYAML    bool
		secrets   []string
		kept      []string
	}{
		{"json", `{"client_keys": ["fake-client"],
  "extension": {"manifest": "x.json", "accounts": [{"id": "a",
    "settings": {"base_url": "https://one.example/v1", "password": {"primary": "fake-json-object"}, "api_key": [{"inner": "fake-json-in-list"}]},
    "credential": {"kind": "api_key", "api_key": "fake-json-credential"}}]},
  "extensions": {"pluxy/x": {"accounts": [{"id": "b", "settings": {"secret": {"deep": ["fake-json-deep"]}, "retries": 2}}]}}}`,
			false,
			[]string{"fake-client", "fake-json-object", "fake-json-in-list", "fake-json-credential", "fake-json-deep"},
			[]string{`"base_url": "https://one.example/v1"`, `"retries": 2`}},
		{"yaml", `api-keys:
  - fake-client
openai-compatibility:
  - name: local
    base-url: https://compat.example.com/v1
    api-key-entries:
      - api-key: fake-yaml-compat
extensions:
  pluxy/x:
    accounts:
      - id: b
        settings:
          base_url: https://one.example/v1
          password:
            primary: fake-yaml-object
          api_key:
            - inner: fake-yaml-in-list
`,
			true,
			[]string{"fake-client", "fake-yaml-compat", "fake-yaml-object", "fake-yaml-in-list"},
			[]string{"  - name: local\n    base-url: https://compat.example.com/v1\n", "base_url: https://one.example/v1"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			red, back := redactChecked(t, tc.src, tc.isYAML, tc.secrets)
			if back != tc.src {
				t.Errorf("round trip is not byte exact:\n%s", back)
			}
			for _, k := range tc.kept {
				if !strings.Contains(red, k) {
					t.Errorf("the redacted document lacks %q:\n%s", k, red)
				}
			}
		})
	}
}

func TestRedactConfigAccountSettingsThroughAliases(t *testing.T) {
	for _, tc := range []struct {
		name, src string
		secrets   []string
	}{
		{"settings", `settings-template: &s
  password:
    nested: fake-alias-nested
extensions:
  pluxy/x:
    accounts:
      - id: a
        settings: *s
`, []string{"fake-alias-nested"}},
		{"account", `account-template: &a
  id: a
  settings:
    api_key:
      - inner: fake-alias-account
extension:
  manifest: x.json
  accounts: [*a]
`, []string{"fake-alias-account"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if _, back := redactChecked(t, tc.src, true, tc.secrets); back != tc.src {
				t.Errorf("round trip is not byte exact:\n%s", back)
			}
		})
	}
	d, err := Parse([]byte("loop: &l\n  next: *l\n  accounts: [*l]\n  settings: {password: {nested: fake-loop}}\n"), true)
	if err != nil {
		t.Fatal(err)
	}
	if got := d.TextSecrets(); !slices.Equal(got, []string{"fake-loop"}) {
		t.Errorf("TextSecrets() of a self-referencing anchor = %q", got)
	}
	var b strings.Builder
	b.WriteString("a0: &a0 {password: fake-deep}\n")
	for i := 1; i <= 40; i++ {
		fmt.Fprintf(&b, "a%d: &a%d {accounts: [{settings: *a%d}, {settings: *a%d}]}\n", i, i, i-1, i-1)
	}
	if d, err = Parse([]byte(b.String()), true); err != nil {
		t.Fatal(err)
	}
	if got := d.TextSecrets(); !slices.Equal(got, []string{"fake-deep"}) {
		t.Errorf("TextSecrets() of nested anchors = %q", got)
	}
}

func TestSecretsOfAliasLoopsAndChains(t *testing.T) {
	var chain strings.Builder
	chain.WriteString("a0: &a0 [fake-chain]\n")
	for i := 1; i <= 40; i++ {
		fmt.Fprintf(&chain, "a%d: &a%d [*a%d, *a%d]\n", i, i, i-1, i-1)
	}
	chain.WriteString("password: *a40\n")
	for name, src := range map[string]string{
		"loop":  "x: &a [*a, fake-loop]\npassword: *a\n",
		"chain": chain.String(),
	} {
		d, err := Parse([]byte(src), true)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		done := make(chan []string, 1)
		go func() { done <- d.TextSecrets() }()
		select {
		case got := <-done:
			if len(got) != 1 {
				t.Errorf("%s: TextSecrets() = %q, want the one value once", name, got)
			}
		case <-time.After(2 * time.Second):
			t.Fatalf("%s: TextSecrets() did not return in 2s", name)
		}
	}
}

func TestRedactAliasesWhereRulesLookAtTheValue(t *testing.T) {
	for _, tc := range []struct {
		name, src string
		secrets   []string
	}{
		{"accounts list", `list: &l
  - id: a
    settings:
      password: {nested: fake-list-nested}
extension:
  manifest: x.json
  accounts: *l
`, []string{"fake-list-nested"}},
		{"merged account", `base: &b
  settings:
    password: {nested: fake-merge-nested}
extension:
  manifest: x.json
  accounts:
    - <<: *b
      id: a
`, []string{"fake-merge-nested"}},
		{"headers", `h: &h
  Authorization: Bearer fake-header-alias
h2: &h2
  X-Api-Key: fake-settings-header
openai-compatibility:
  - name: local
    base-url: https://compat.example.com/v1
    headers: *h
extension:
  manifest: x.json
  accounts:
    - id: a
      settings:
        headers: *h2
`, []string{"Bearer fake-header-alias", "fake-settings-header"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if _, back := redactChecked(t, tc.src, true, tc.secrets); back != tc.src {
				t.Errorf("round trip is not byte exact:\n%s", back)
			}
		})
	}
}

func TestRedactBelowSecretKeysOutsideSettings(t *testing.T) {
	for _, tc := range []struct {
		name, src string
		isYAML    bool
		secrets   []string
		kept      []string
	}{
		{"extension-wide settings", `extensions:
  pluxy/x:
    settings:
      password:
        nested: fake-ext-nested
`, true, []string{"fake-ext-nested"}, nil},
		{"extension-wide settings, json", `{"extensions": {"pluxy/x": {"settings": {"password": {"nested": "fake-ext-json"}}}}}`,
			false, []string{"fake-ext-json"}, nil},
		{"mapping", `management:
  secret-key:
    primary: fake-inline-map
`, true, []string{"fake-inline-map"}, nil},
		{"mapping through an alias", `template: &t
  nested: fake-aliased-map
routing:
  token: *t
`, true, []string{"fake-aliased-map"}, nil},
		{"list of mappings", `password:
  - user: fake-list-map
`, true, []string{"fake-list-map"}, nil},
		{"list of mappings through an alias", `template: &l
  - user: fake-aliased-list
server:
  private-key: *l
`, true, []string{"fake-aliased-list"}, nil},
		{"api-keys below the top", `access:
  api-keys:
    primary: fake-nested-api-keys
`, true, []string{"fake-nested-api-keys"}, nil},
		{"provider list below the top", `extensions:
  pluxy/x:
    codex-api-key:
      - base-url: fake-not-a-section
`, true, []string{"fake-not-a-section"}, nil},
		{"secret mapping in a provider entry", `codex-api-key:
  - api-key: fake-entry-key
    base-url: https://codex.example.com
    private-key:
      inner: fake-entry-inner
`, true, []string{"fake-entry-key", "fake-entry-inner"}, []string{"base-url: https://codex.example.com"}},
		{"provider sections through an alias", `groups: &g
  - api-key: fake-aliased-section
    base-url: https://codex.example.com
codex-api-key: *g
sections: &s
  claude:
    - keys:
        - api-key: fake-aliased-v8
      base-url: https://claude.example.com
api-keys: *s
`, true, []string{"fake-aliased-section", "fake-aliased-v8"},
			[]string{"base-url: https://codex.example.com", "base-url: https://claude.example.com"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			red, back := redactChecked(t, tc.src, tc.isYAML, tc.secrets)
			if back != tc.src {
				t.Errorf("round trip is not byte exact:\n%s", back)
			}
			for _, k := range tc.kept {
				if !strings.Contains(red, k) {
					t.Errorf("the redacted document lacks %q:\n%s", k, red)
				}
			}
		})
	}
}

func TestRedactAccountSettingNamedLikeAnAuthValue(t *testing.T) {
	names := []string{
		"authorization", "auth", "bearer", "cookie", "cookies", "key", "credentials", "pwd", "pass", "passwd",
		"session", "signature", "jwt", "sig", "code", "api_key", "password", "token",
	}
	shown := []string{"base_url", "max_tokens", "token_url", "key_id", "partition_key", "secret_name", "keys"}
	for _, name := range names {
		t.Run("json/"+name, func(t *testing.T) {
			src := `{"client_keys": ["fake-client-key-1"], "extensions": {"pluxy/x": {"accounts": [{"id": "b", "settings": {"` +
				name + `": "fake-setting-value-123456", "` + strings.Join(shown, `": "kept-value", "`) + `": "kept-value"}}]}}}`
			redactRoundTrip(t, src, false, []string{"fake-setting-value-123456"}, []string{`"base_url": "kept-value"`, `"token_url": "kept-value"`, `"keys": "kept-value"`})
		})
		t.Run("yaml/"+name, func(t *testing.T) {
			src := "extensions:\n  pluxy/x:\n    accounts:\n      - id: b\n        settings:\n          " + name + ": fake-setting-value-123456\n"
			for _, s := range shown {
				src += "          " + s + ": kept-value\n"
			}
			redactRoundTrip(t, src, true, []string{"fake-setting-value-123456"}, []string{"base_url: kept-value", "token_url: kept-value", "keys: kept-value"})
		})
	}
}

func TestRedactKeepsCoreOwnKeyNamesVisible(t *testing.T) {
	for _, tc := range []struct {
		name, src string
		isYAML    bool
		shown     []string
	}{
		{"json", `{"client_keys": ["fake-client-key-1"], "tls": {"enable": true, "cert": "cert.pem", "key": "key.pem"},
  "packages": {"trusted_keys": [{"name": "acme", "key": "RWQ1234567890abcdefghijklm"}]}}`, false,
			[]string{`"key": "key.pem"`, `"key": "RWQ1234567890abcdefghijklm"`}},
		{"yaml", `api-keys:
  - fake-client-key-1
tls:
  enable: true
  cert: cert.pem
  key: key.pem
packages:
  trusted_keys:
    - name: acme
      key: RWQ1234567890abcdefghijklm
`, true, []string{"key: key.pem", "key: RWQ1234567890abcdefghijklm"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			redactRoundTrip(t, tc.src, tc.isYAML, []string{"fake-client-key-1"}, tc.shown)
			if got := mustParse(t, tc.src, tc.isYAML).TextSecrets(); !slices.Equal(got, []string{"fake-client-key-1"}) {
				t.Errorf("TextSecrets() = %q, want only the client key", got)
			}
		})
	}
}

func TestRedactAccountSettingNamedLikeAnAuthValueHoldingNoString(t *testing.T) {
	const prefix = `"pluxy-redacted-`
	src := `{"extensions": {"pluxy/x": {"accounts": [{"id": "b", "settings": {
  "session": 123456789012,
  "jwt": true,
  "cookie": false,
  "bearer": null,
  "auth": {"user": "fake-auth-user", "on": true, "ids": [7654321098, "fake-auth-listed"]},
  "cookies": ["fake-cookie-1", {"inner": "fake-cookie-2"}]}}]}}}`
	red := redactRoundTrip(t, src, false,
		[]string{"123456789012", "fake-auth-user", "7654321098", "fake-auth-listed", "fake-cookie-1", "fake-cookie-2"},
		[]string{`"jwt": true`, `"cookie": false`, `"bearer": null`, `"on": true`})
	if !regexp.MustCompile(`"session": "pluxy-redacted-[0-9a-f]{24}"`).MatchString(red) {
		t.Errorf("session is not a placeholder:\n%s", red)
	}
	if n := strings.Count(red, prefix); n != 6 {
		t.Errorf("%d placeholders in the redacted document, want 6:\n%s", n, red)
	}
}

func TestRedactSettingsOfOneAccountOrAddOnUsesTheWiderNames(t *testing.T) {
	src := `{"key": "fake-setting-key-123", "key_id": "kept", "tls": {"key": "fake-nested-key-123"}}`
	r := NewRedactor()
	red, err := r.RedactSettings([]byte(src))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(red), "fake-setting-key-123") || strings.Contains(string(red), "fake-nested-key-123") ||
		!strings.Contains(string(red), `"key_id": "kept"`) {
		t.Errorf("RedactSettings = %s", red)
	}
	if got := SettingsSecrets([]byte(src)); !slices.Equal(sorted(got), []string{"fake-nested-key-123", "fake-setting-key-123"}) {
		t.Errorf("SettingsSecrets = %q", got)
	}
}
