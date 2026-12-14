package configdoc

import (
	"encoding/json"
	"errors"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"gopkg.in/yaml.v3"

	"github.com/stdotwork/pluxy/next/sdk/payload"
)

func applyBody(d *Doc, body string) error {
	changes, err := ParseSettings([]byte(body))
	if err != nil {
		return err
	}
	return d.ApplySettings(changes)
}

func applied(t *testing.T, src string, isYAML bool, body string) string {
	t.Helper()
	return edited(t, src, isYAML, func(d *Doc) error { return applyBody(d, body) })
}

func tryApply(t *testing.T, src string, isYAML bool, body string) (string, error) {
	t.Helper()
	d := mustParse(t, src, isYAML)
	if err := applyBody(d, body); err != nil {
		return "", err
	}
	b, err := d.Bytes()
	return string(b), err
}

func TestSettingsNamesAreTheConfigKeys(t *testing.T) {
	got := applied(t, editJSON, false, `{"routing": {
		"strategy": "weighted", "session_affinity": {"enabled": true, "ttl_ms": 7200000}, "force_model_prefix": true,
		"request_retry": 3, "max_accounts": 2, "max_wait_ms": 5000, "max_attempts": 4,
		"disable_cooling": true, "transient_error_cooldown_ms": 20000, "quota_response_mode": "retryable",
		"pause_provider_after": 7, "max_provider_attempts": 2, "quota_refresh_ms": 60000, "explain": false},
		"logs": {"to_file": true, "max_total_size_mb": 50, "request_log": true, "error_logs_max_files": 3},
		"usage": {"enabled": false, "max_events": 500, "max_age_ms": 3600000, "keep_days": 7},
		"drop_policy": "reject", "cors": {"allowed_origins": ["https://app.example.com"]}}`)
	cfg := loads(t, got, false)
	r := cfg.Routing
	if r.Strategy != "weighted" || r.MaxAccounts != 2 || r.MaxWaitMS != 5000 || r.MaxAttempts != 4 || r.SessionAffinity == nil || r.SessionAffinity.TTLMS != 7200000 ||
		!r.ForceModelPrefix || r.RequestRetry == nil || *r.RequestRetry != 3 || !r.DisableCooling || r.TransientErrorCooldownMS != 20000 ||
		r.QuotaResponseMode != "retryable" || r.PauseAfter() != 7 || r.ProviderAttempts() != 2 || r.QuotaRefresh() != time.Minute || r.ExplainOn() {
		t.Errorf("routing = %+v in\n%s", r, got)
	}
	if !cfg.Logs.ToFile || cfg.Logs.MaxTotalSizeMB != 50 || !cfg.Logs.RequestLog || cfg.Logs.ErrorLogs() != 3 {
		t.Errorf("logs = %+v", cfg.Logs)
	}
	if cfg.Usage.On() || cfg.Usage.MaxEvents != 500 || cfg.Usage.MaxAgeMS != 3600000 || cfg.Usage.KeepDaysValue() != 7 {
		t.Errorf("usage = %+v", cfg.Usage)
	}
	if cfg.DropPolicy != "reject" || !slices.Equal(cfg.CORS.AllowedOrigins, []string{"https://app.example.com"}) {
		t.Errorf("drop_policy %q, cors %v", cfg.DropPolicy, cfg.CORS.AllowedOrigins)
	}
	if !strings.HasPrefix(got, "{\n  \"listen\"") || strings.Index(got, `"listen"`) > strings.Index(got, `"routing"`) {
		t.Errorf("indent or key order lost:\n%s", got)
	}
}

func TestEverySettingLoadsFromTheKeyItIsWrittenTo(t *testing.T) {
	for _, s := range Settings {
		if s.Kind == Object || s.write != nil || strings.Contains(s.Name, anyExtension) {
			continue
		}
		var value any
		switch s.Kind {
		case Boolean:
			value = s.Default != true
		case Integer:
			value = int64(1)
			if s.Min != nil && *s.Min > 1 {
				value = *s.Min
			}
		case Text:
			value = "x"
			if len(s.Values) > 0 {
				value = s.Values[len(s.Values)-1]
			}
		case List:
			continue
		}
		if s.Name == "tls.enable" {
			continue
		}
		body, _ := json.Marshal(nest(s.path(), value))
		got := applied(t, editJSON, false, string(body))
		var raw map[string]any
		if err := json.Unmarshal([]byte(got), &raw); err != nil {
			t.Fatal(err)
		}
		at := any(raw)
		for _, k := range s.path() {
			at = at.(map[string]any)[k]
		}
		if jsonText(at) != jsonText(value) {
			t.Errorf("%s: wrote %v, file holds %v", s.Name, value, at)
		}
	}
}

func nest(path []string, value any) any {
	for i := len(path) - 1; i >= 0; i-- {
		value = map[string]any{path[i]: value}
	}
	return value
}

func jsonText(v any) string {
	b, _ := json.Marshal(v)
	return string(b)
}

func TestSettingsNullPutsBackTheDefault(t *testing.T) {
	set := applied(t, editJSON, false, `{"routing": {"max_wait_ms": 9000, "request_retry": 2, "timeouts": {"idle_ms": 1000}}, "logs": {"to_file": true}}`)
	got := applied(t, set, false, `{"routing": {"max_wait_ms": null, "request_retry": null, "timeouts": null}, "logs": null}`)
	cfg := loads(t, got, false)
	if cfg.Routing.MaxWaitMS != 0 || cfg.Routing.RequestRetry != nil || cfg.Routing.Timeouts != nil || cfg.Logs.ToFile {
		t.Errorf("after null: routing %+v logs %+v", cfg.Routing, cfg.Logs)
	}
	if strings.Contains(got, `"routing"`) || strings.Contains(got, `"logs"`) {
		t.Errorf("empty sections left behind:\n%s", got)
	}
	if _, err := tryApply(t, editJSON, false, `{"listen": null}`); !errors.Is(err, ErrInvalid) || !strings.Contains(err.Error(), "listen has no default") {
		t.Errorf("listen null: %v", err)
	}
	yamlSet := applied(t, editYAMLV8, true, `{"routing": {"max_accounts": 3}}`)
	yamlGot := applied(t, yamlSet, true, `{"routing": {"max_accounts": null, "explain": null}}`)
	if strings.Contains(yamlGot, "max-retry-credentials") || loads(t, yamlGot, true).Routing.MaxAccounts != 0 {
		t.Errorf("yaml null left the key:\n%s", yamlGot)
	}
}

func TestUnknownSettingsNameCloseMatches(t *testing.T) {
	for body, want := range map[string]string{
		`{"routing": {"max_wait": 5}}`:                           `there is no setting "routing.max_wait": did you mean routing.max_wait_ms`,
		`{"routing": {"retry": {"max-retry-interval": 5}}}`:      `there is no setting "routing.retry.max-retry-interval": it is now routing.max_wait_ms, in milliseconds`,
		`{"observability": {"logs": {"logging-to-file": true}}}`: `it is now logs.to_file`,
		`{"proxy-url": ""}`:                                      `it is now proxy_url`,
		`{"model_names": {}}`:                                    `it is now extensions.<id>.model_alias and extensions.<id>.excluded_models`,
		`{"logs": {"tofile": true}}`:                             `did you mean logs.to_file`,
		`{"routing": {"session_affinity": {"ttl": 5}}}`:          `did you mean routing.session_affinity.ttl_ms`,
		`{"wibble": 1}`:                                          `there is no setting "wibble" (pluxy settings list shows every setting)`,
		`{"logs.request_log": true}`:                             `"logs.request_log" is a setting's name, but a body nests its settings: send {"logs": {"request_log": <value>}}`,
	} {
		_, err := ParseSettings([]byte(body))
		if !errors.Is(err, ErrInvalid) || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: err = %v, want it to say %q", body, err, want)
		}
	}
}

func TestSettingsTypeErrorsArePlain(t *testing.T) {
	for body, want := range map[string]string{
		`{"logs": {"to_file": "yes"}}`:                     `logs.to_file takes true or false, not "yes"`,
		`{"routing": {"max_wait_ms": "abc"}}`:              `routing.max_wait_ms takes a whole number of milliseconds, not "abc"`,
		`{"routing": {"max_wait_ms": 1.5}}`:                `routing.max_wait_ms takes a whole number of milliseconds, not 1.5`,
		`{"routing": {"max_wait_ms": -1}}`:                 `routing.max_wait_ms must be between 0 and 2592000000 milliseconds (30 days)`,
		`{"drop_policy": "maybe"}`:                         `drop_policy takes report or reject, not "maybe"`,
		`{"trusted_proxies": "1.2.3.4"}`:                   `trusted_proxies takes a list, not "1.2.3.4"`,
		`{"routing": 5}`:                                   `routing is a group of settings`,
		`{"hash": "x"}`:                                    `hash is shown by GET /settings and cannot be changed`,
		`{"routing": {"request_retry": 1001}}`:             `routing.request_retry must be between 0 and 1000`,
		`{"routing": {"max_accounts": -1}}`:                `routing.max_accounts must be 0 or more`,
		`{"routing": {"transient_error_cooldown_ms": -2}}`: `must be between -1 and 2592000000 milliseconds`,
	} {
		_, err := tryApply(t, editJSON, false, body)
		if !errors.Is(err, ErrInvalid) || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: err = %v, want it to say %q", body, err, want)
		}
	}
}

func TestSettingsStrategy(t *testing.T) {
	for in, want := range map[string]string{
		"round-robin": "round-robin", " weighted ": "weighted", "fill-first": "fill-first", "least-active": "least-active",
		"soonest-reset": "soonest-reset", " acme/pace/weekly ": "acme/pace/weekly",
	} {
		got := applied(t, editJSON, false, `{"routing": {"strategy": "`+in+`"}}`)
		if s := loads(t, got, false).Routing.Strategy; s != want {
			t.Errorf("strategy %q gives %q, want %q", in, s, want)
		}
	}
	gotYAML := applied(t, editYAMLV8, true, `{"routing": {"strategy": "weighted"}}`)
	if !strings.Contains(gotYAML, "strategy: weighted-round-robin") || loads(t, gotYAML, true).Routing.Strategy != "weighted" {
		t.Errorf("config.yaml weighted:\n%s", gotYAML)
	}
	for _, bad := range []string{"wrr", "Weighted", "weighted-round-robin", "ff", "acme/weekly", ""} {
		if _, err := tryApply(t, editJSON, false, `{"routing": {"strategy": "`+bad+`"}}`); !errors.Is(err, ErrInvalid) {
			t.Errorf("strategy %q: err = %v, want ErrInvalid", bad, err)
		}
	}
}

func TestSettingsSessionAffinity(t *testing.T) {
	on := applied(t, editJSON, false, `{"routing": {"session_affinity": {"enabled": true, "ttl_ms": 1800000}}}`)
	if a := loads(t, on, false).Routing.SessionAffinity; a == nil || a.TTLMS != 1800000 {
		t.Errorf("affinity = %+v", a)
	}
	off := applied(t, on, false, `{"routing": {"session_affinity": {"enabled": false}}}`)
	if a := loads(t, off, false).Routing.SessionAffinity; a == nil || a.Enabled == nil || *a.Enabled || a.TTLMS != 1800000 {
		t.Errorf("affinity = %+v, want off with the ttl kept", a)
	}
	for _, body := range []string{
		`{"routing": {"session_affinity": {"ttl_ms": 3600000}}}`,
	} {
		if _, err := tryApply(t, off, false, body); !errors.Is(err, ErrInvalid) {
			t.Errorf("ttl with affinity off: err = %v", err)
		}
	}
	if _, err := tryApply(t, on, false, `{"routing": {"session_affinity": {"enabled": false, "ttl_ms": 3600000}}}`); !errors.Is(err, ErrInvalid) {
		t.Errorf("ttl with affinity turned off in the same patch: err = %v", err)
	}
	for _, bad := range []string{"0", "999", "2592000001"} {
		if _, err := tryApply(t, editJSON, false, `{"routing": {"session_affinity": {"ttl_ms": `+bad+`}}}`); !errors.Is(err, ErrInvalid) {
			t.Errorf("ttl %s: err = %v", bad, err)
		}
	}
	yamlOn := applied(t, editYAMLV8, true, `{"routing": {"session_affinity": {"enabled": true, "ttl_ms": 7200000}}}`)
	if !strings.Contains(yamlOn, "session-affinity-ttl: 2h") || loads(t, yamlOn, true).Routing.AffinityTTL() != 2*time.Hour {
		t.Errorf("config.yaml ttl:\n%s", yamlOn)
	}
	yamlOff := applied(t, yamlOn, true, `{"routing": {"session_affinity": {"enabled": false}}}`)
	if loads(t, yamlOff, true).Routing.AffinityOn() {
		t.Errorf("config.yaml affinity still on:\n%s", yamlOff)
	}
}

func TestSettingsInAConfigYAML(t *testing.T) {
	t.Run("cpa names, seconds where cpa counts seconds", func(t *testing.T) {
		got := applied(t, editYAMLV8, true, `{"routing": {"max_accounts": 2, "max_wait_ms": 5000, "request_retry": 2, "disable_cooling": true, "transient_error_cooldown_ms": -1, "force_model_prefix": true}}`)
		var raw struct {
			Routing struct {
				Force    bool           `yaml:"force-model-prefix"`
				Retry    map[string]int `yaml:"retry"`
				Cooldown map[string]any `yaml:"cooldown"`
			} `yaml:"routing"`
		}
		if err := yaml.Unmarshal([]byte(got), &raw); err != nil {
			t.Fatal(err)
		}
		x := raw.Routing
		if !x.Force || x.Retry["max-retry-credentials"] != 2 || x.Retry["max-retry-interval"] != 5 || x.Retry["request-retry"] != 2 ||
			x.Cooldown["disable-cooling"] != true || x.Cooldown["transient-error-cooldown-seconds"] != -1 {
			t.Errorf("routing = %+v in\n%s", x, got)
		}
		r := loads(t, got, true).Routing
		if r.MaxAccounts != 2 || r.MaxWaitMS != 5000 || r.TransientErrorCooldownMS != -1 {
			t.Errorf("read back = %+v", r)
		}
		if !strings.Contains(got, "# default") || !strings.Contains(got, "# my config") {
			t.Errorf("comments lost:\n%s", got)
		}
	})
	t.Run("older spelling when only that exists", func(t *testing.T) {
		got := applied(t, editYAMLOld, true, `{"routing": {"max_accounts": 2, "max_wait_ms": 5000}}`)
		if strings.Count(got, "max-retry-credentials:") != 1 || !strings.Contains(got, "max-retry-credentials: 2") || !strings.Contains(got, "max-retry-interval: 5") || strings.Contains(got, "retry:") {
			t.Errorf("older keys not updated in place:\n%s", got)
		}
	})
	t.Run("the v8 path wins when both exist", func(t *testing.T) {
		got := applied(t, editYAMLOld+"routing:\n  retry:\n    max-retry-credentials: 7\n", true, `{"routing": {"max_accounts": 3}}`)
		if loads(t, got, true).Routing.MaxAccounts != 3 || !strings.Contains(got, "max-retry-credentials: 1\n") {
			t.Errorf("got\n%s", got)
		}
	})
	t.Run("whole seconds only", func(t *testing.T) {
		if _, err := tryApply(t, editYAMLV8, true, `{"routing": {"max_wait_ms": 1500}}`); !errors.Is(err, ErrYAMLConflict) || !strings.Contains(err.Error(), "not whole seconds") {
			t.Errorf("err = %v", err)
		}
	})
	t.Run("json-only settings are refused", func(t *testing.T) {
		for _, body := range []string{
			`{"routing": {"nonstream_keepalive_ms": 2500}}`, `{"routing": {"max_attempts": 2}}`, `{"routing": {"quota_refresh_ms": 0}}`,
			`{"routing": {"explain": false}}`, `{"routing": {"timeouts": {"header_ms": 15000}}}`, `{"models": {"catalogue_refresh": false}}`,
			`{"usage": {"keep_days": 14}}`, `{"usage": {"max_events": 14}}`, `{"extensions": {"pluxy/claude": {"excluded_models": ["a"]}}}`,
			`{"models": {"prices": {}}}`,
		} {
			if _, err := tryApply(t, editYAMLV8, true, body); !errors.Is(err, ErrYAMLConflict) {
				t.Errorf("%s: err = %v, want ErrYAMLConflict", body, err)
			}
		}
		if got, err := tryApply(t, editYAMLV8, true, `{"routing": {"timeouts": null}}`); err != nil || got != editYAMLV8 {
			t.Errorf("timeouts null on yaml = %v; want it unchanged", err)
		}
	})
	t.Run("packages, drop policy and trusted proxies", func(t *testing.T) {
		for name, src := range map[string]string{"v8": editYAMLV8, "older layout": editYAMLOld + "trusted-proxies:\n  - 192.168.1.1\n"} {
			got := applied(t, src, true, `{"packages": {"update_check": true, "auto_update": true}, "trusted_proxies": ["127.0.0.1", "10.0.0.0/8"], "drop_policy": "reject"}`)
			cfg := loads(t, got, true)
			if !cfg.Packages.UpdateCheck || !cfg.Packages.AutoUpdate || !slices.Equal(cfg.TrustedProxies, []string{"127.0.0.1", "10.0.0.0/8"}) || cfg.DropPolicy != "reject" {
				t.Fatalf("%s: %+v %q %q in\n%s", name, cfg.Packages, cfg.TrustedProxies, cfg.DropPolicy, got)
			}
			got = applied(t, got, true, `{"trusted_proxies": []}`)
			if len(loads(t, got, true).TrustedProxies) != 0 || strings.Contains(got, "trusted-proxies") {
				t.Fatalf("%s: after clearing:\n%s", name, got)
			}
		}
	})
}

func TestSettingsTimeouts(t *testing.T) {
	withTimeouts := `{
  "listen": "127.0.0.1:8400",
  "client_keys": ["fake-key-one"],
  "management_key": "fake-old-management",
  "routing": {"timeouts": {"header_ms": 15000}}
}
`
	got := applied(t, withTimeouts, false, `{"routing":{"timeouts":{"idle_ms":90000,"total_ms":0}}}`)
	r := loads(t, got, false).Routing
	if r.Timeouts == nil || *r.Timeouts.HeaderMS != 15000 || *r.Timeouts.IdleMS != 90000 || *r.Timeouts.TotalMS != 0 {
		t.Errorf("routing.timeouts = %+v in\n%s", r.Timeouts, got)
	}
	for _, body := range []string{
		`{"routing":{"timeouts":{"header_ms":-1}}}`, `{"routing":{"timeouts":{"idle_ms":2592000001}}}`,
		`{"routing":{"timeouts":{"header_ms":1.5}}}`, `{"routing":{"timeouts":{"header_seconds":1}}}`, `{"routing":{"timeouts":5}}`,
	} {
		if _, err := tryApply(t, withTimeouts, false, body); !errors.Is(err, ErrInvalid) {
			t.Errorf("%s: err = %v, want ErrInvalid", body, err)
		}
	}
	got = applied(t, withTimeouts, false, `{"routing":{"timeouts":null}}`)
	if strings.Contains(got, `"timeouts"`) {
		t.Errorf("null left the section:\n%s", got)
	}
}

func TestSettingsPayload(t *testing.T) {
	rules := `{"override":[{"models":[{"name":"gpt-*","protocol":"codex"}],"params":{"service_tier":"priority","n":128000,"on":"true"}}],` +
		`"filter":[{"models":[{"name":"gpt-*"}],"params":["tools.#(name==\"apply_patch\")"]}]}`
	want := payload.Rules{
		Override: []payload.Rule{{Models: []payload.Model{{Name: "gpt-*", Protocol: "codex"}}, Params: map[string]any{"service_tier": "priority", "n": float64(128000), "on": "true"}}},
		Filter:   []payload.FilterRule{{Models: []payload.Model{{Name: "gpt-*"}}, Params: []string{`tools.#(name=="apply_patch")`}}},
	}
	for _, c := range []struct {
		name, src, key string
		isYAML         bool
	}{
		{"json", editJSON, `"payload": {`, false},
		{"v8", editYAMLV8, "requests:\n  payload:\n    override:", true},
		{"older", editYAMLOld + "payload:\n  filter: []\n", "\npayload:\n  override:", true},
	} {
		t.Run(c.name, func(t *testing.T) {
			got := applied(t, c.src, c.isYAML, `{"payload": `+rules+`}`)
			if !strings.Contains(got, c.key) {
				t.Errorf("no %q in\n%s", c.key, got)
			}
			if cfg := loads(t, got, c.isYAML); cfg.Payload == nil || !reflect.DeepEqual(*cfg.Payload, want) {
				t.Errorf("payload read back %+v, want %+v", cfg.Payload, want)
			}
			removed := applied(t, got, c.isYAML, `{"payload": null}`)
			if cfg := loads(t, removed, c.isYAML); cfg.Payload != nil || strings.Contains(removed, "payload:") || strings.Contains(removed, `"payload"`) {
				t.Errorf("null left payload rules in\n%s", removed)
			}
		})
	}
	if _, err := tryApply(t, editJSON, false, `{"payload": {"filter":[{"models":[{"name":"m"}],"params":["tools.*"]}]}}`); !errors.Is(err, ErrInvalid) || !strings.Contains(err.Error(), `payload.filter[0].params: path "tools.*"`) {
		t.Errorf("a wildcard path: err = %v", err)
	}
	if _, err := tryApply(t, editJSON, false, `{"payload": {"filters":[]}}`); !errors.Is(err, ErrInvalid) || !strings.Contains(err.Error(), `unknown field "filters"`) {
		t.Errorf("a misspelt list: err = %v", err)
	}
}

func TestSettingsListenAndAllowRemote(t *testing.T) {
	body := `{"listen": "0.0.0.0:9000", "management_allow_remote": true}`
	cfg := loads(t, applied(t, editJSON, false, body), false)
	if cfg.Listen != "0.0.0.0:9000" || !cfg.ManagementAllowRemote {
		t.Errorf("listen %q, allow remote %v", cfg.Listen, cfg.ManagementAllowRemote)
	}
	for name, src := range map[string]string{"v8": editYAMLV8, "older layout": editYAMLOld} {
		got := applied(t, src, true, body)
		cfg := loads(t, got, true)
		if cfg.Listen != "0.0.0.0:9000" || !cfg.ManagementAllowRemote || strings.Count(got, "host:") != 1 || strings.Count(got, "port:") != 1 {
			t.Errorf("%s: listen %q, allow remote %v in\n%s", name, cfg.Listen, cfg.ManagementAllowRemote, got)
		}
	}
	for _, bad := range []string{"", "8400", "127.0.0.1", "127.0.0.1:http", "127.0.0.1:70000", "127.0.0.1:-1"} {
		if _, err := tryApply(t, editJSON, false, `{"listen": "`+bad+`"}`); !errors.Is(err, ErrInvalid) {
			t.Errorf("listen %q: err = %v, want ErrInvalid", bad, err)
		}
	}
	if cfg := loads(t, applied(t, editYAMLV8, true, `{"listen": ":8317"}`), true); cfg.Listen != ":8317" {
		t.Errorf("listen = %q", cfg.Listen)
	}
}

func TestSettingsTLS(t *testing.T) {
	certFile := filepath.Join(t.TempDir(), "pluxy", "cert.pem")
	keyFile := filepath.Join(t.TempDir(), "pluxy", "key.pem")
	cert, _ := json.Marshal(" " + certFile + " ")
	key, _ := json.Marshal(" " + keyFile + " ")
	body := `{"tls": {"enable": true, "cert": ` + string(cert) + `, "key": ` + string(key) + `}}`
	cfg := loads(t, applied(t, editJSON, false, body), false)
	if !cfg.TLS.Enable || cfg.TLS.Cert != certFile || cfg.TLS.Key != keyFile {
		t.Errorf("tls = %+v", cfg.TLS)
	}
	for name, src := range map[string]string{"v8": editYAMLV8, "older layout": editYAMLOld + "tls:\n  enable: false\n"} {
		got := applied(t, src, true, body)
		cfg := loads(t, got, true)
		if !cfg.TLS.Enable || cfg.TLS.Cert != certFile || cfg.TLS.Key != keyFile || strings.Count(got, "tls:") != 1 {
			t.Errorf("%s: tls = %+v in\n%s", name, cfg.TLS, got)
		}
	}
}

func TestSettingsModelsAndExtensions(t *testing.T) {
	got := applied(t, editJSON, false, `{"models": {"catalogue_refresh": false}, "trusted_proxies": [" 127.0.0.1 ", "10.0.0.0/8", "::1"],
		"extensions": {"pluxy/claude": {"model_alias": [{"name": "claude-sonnet-4-5", "alias": "sonnet", "fork": true, "display_name": "Sonnet"}], "excluded_models": ["claude-3-*"]}}}`)
	cfg := loads(t, got, false)
	if cfg.Models.CatalogueRefreshOn() || !slices.Equal(cfg.TrustedProxies, []string{"127.0.0.1", "10.0.0.0/8", "::1"}) {
		t.Fatalf("loaded %v %q", cfg.Models.CatalogueRefreshOn(), cfg.TrustedProxies)
	}
	ext := cfg.Extensions["pluxy/claude"]
	if len(ext.ModelAlias) != 1 || ext.ModelAlias[0].Alias != "sonnet" || !ext.ModelAlias[0].Fork || !slices.Equal(ext.ExcludedModels, []string{"claude-3-*"}) {
		t.Fatalf("extensions[pluxy/claude] = %+v", ext)
	}
	got = applied(t, got, false, `{"extensions": {"pluxy/claude": {"excluded_models": []}}, "trusted_proxies": []}`)
	cfg = loads(t, got, false)
	if ext := cfg.Extensions["pluxy/claude"]; len(ext.ModelAlias) != 1 || len(ext.ExcludedModels) != 0 || strings.Contains(got, "trusted_proxies") {
		t.Fatalf("clearing: %+v\n%s", ext, got)
	}
	got = applied(t, got, false, `{"extensions": {"pluxy/claude": null}}`)
	if cfg := loads(t, got, false); len(cfg.Extensions) != 0 || strings.Contains(got, `"extensions"`) {
		t.Fatalf("null should remove both and prune:\n%s", got)
	}
	for body, want := range map[string]string{
		`{"usage": {"keep_days": -1}}`:                                       "usage.keep_days",
		`{"trusted_proxies": ["127.0.0.1", "not-an-ip"]}`:                    "not-an-ip",
		`{"trusted_proxies": ["fe80::1%eth0"]}`:                              "fe80::1%eth0",
		`{"extensions": {"claude": {"excluded_models": ["a"]}}}`:             "publisher/name",
		`{"extensions": {"pluxy/claude": {"model_alias": [{"name": "m"}]}}}`: "needs a name and an alias",
		`{"extensions": {"pluxy/claude": {"nope": []}}}`:                     `there is no setting "extensions.pluxy/claude.nope"`,
		`{"extensions": null}`:                                               "keyed by package ID",
	} {
		if _, err := tryApply(t, editJSON, false, body); !errors.Is(err, ErrInvalid) || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: err = %v, want %q", body, err, want)
		}
	}
	got = applied(t, editJSON, false, `{"extensions": {"acme.io/tool": {"excluded_models": ["x"]}}}`)
	if !slices.Equal(loads(t, got, false).Extensions["acme.io/tool"].ExcludedModels, []string{"x"}) {
		t.Errorf("a package ID with a dot:\n%s", got)
	}
}

func TestEmptyPatchChangesNothing(t *testing.T) {
	for _, body := range []string{`{}`, `{"routing": {}}`} {
		if got, err := tryApply(t, editJSON, false, body); err != nil || got != editJSON {
			t.Errorf("%s: %q, %v", body, got, err)
		}
	}
}
