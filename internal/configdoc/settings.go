package configdoc

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/netip"
	"slices"
	"strings"
	"time"

	"gopkg.in/yaml.v3"

	"github.com/stdotwork/pluxy/internal/proxyurl"
	"github.com/stdotwork/pluxy/internal/route"
	"github.com/stdotwork/pluxy/internal/usage"
	"github.com/stdotwork/pluxy/sdk/protocol"
)

type Kind string

const (
	Boolean Kind = "boolean"
	Integer Kind = "integer"
	Text    Kind = "string"
	List    Kind = "list"
	Object  Kind = "object"
)

var ErrYAMLConflict = errors.New("unsupported in config.yaml")

const (
	monthMS       = 30 * 24 * 60 * 60 * 1000
	extensionsKey = "extensions"
	anyExtension  = "<id>"
)

type Setting struct {
	Name        string
	Kind        Kind
	Unit        string
	Values      []string
	Min, Max    *int64
	Default     any
	Restart     bool
	About       string
	YAML        []string
	YAMLShown   string
	YAMLSeconds bool
	Fixed       bool
	write       func(d *Doc, c Change) error
}

func (s *Setting) YAMLName() string {
	if s.YAMLShown != "" {
		return s.YAMLShown
	}
	if len(s.YAML) > 0 {
		return s.YAML[0]
	}
	return ""
}

func (s *Setting) path() []string { return strings.Split(s.Name, ".") }

type Change struct {
	Setting *Setting
	Path    []string
	Value   json.RawMessage
}

func (c Change) Name() string { return strings.Join(c.Path, ".") }

func (c Change) reset() bool { return c.Value == nil }

func limit(n int64) *int64 { return &n }

var Settings = []*Setting{
	{Name: "routing.strategy", Kind: Text, Values: route.Strategies, Default: route.DefaultStrategy, YAML: []string{"routing.strategy"}, write: writeStrategy,
		About: "How the accounts of a model share requests; a package's strategy is named <package>/<strategy> (pluxy strategy list)."},
	{Name: "routing.session_affinity.enabled", Kind: Boolean, Default: true, YAML: []string{"routing.session-affinity"},
		About: "Keeps each conversation on the account it started on, so the provider's prompt cache keeps working."},
	{Name: "routing.session_affinity.ttl_ms", Kind: Integer, Unit: "ms", Default: 3600000, YAML: []string{"routing.session-affinity-ttl"}, write: writeAffinityTTL,
		About: "How long a quiet conversation keeps its account.", Min: limit(1000), Max: limit(monthMS)},
	{Name: "routing.force_model_prefix", Kind: Boolean, Default: false, YAML: []string{"routing.force-model-prefix", "force-model-prefix"},
		About: "An account with a prefix serves its models only as <prefix>/<model>."},
	{Name: "routing.max_attempts", Kind: Integer, Default: 0,
		About: "Most upstream tries per request, counting the first; 0 is no fixed limit.", Min: limit(0)},
	{Name: "routing.max_accounts", Kind: Integer, Default: 0, YAML: []string{"routing.retry.max-retry-credentials", "max-retry-credentials"},
		About: "Most accounts one request tries in a round; 0 is no limit.", Min: limit(0)},
	{Name: "routing.max_wait_ms", Kind: Integer, Unit: "ms", Default: 0, YAML: []string{"routing.retry.max-retry-interval", "max-retry-interval"}, YAMLSeconds: true,
		About: "Longest one request waits for a blocked account; 0 fails at once.", Min: limit(0), Max: limit(monthMS)},
	{Name: "routing.request_retry", Kind: Integer, Default: nil, YAML: []string{"routing.retry.request-retry", "request-retry"},
		About: "Extra rounds over every account when all of them fail; unset leaves it to pluxy.", Min: limit(0), Max: limit(1000)},
	{Name: "routing.disable_cooling", Kind: Boolean, Default: false, YAML: []string{"routing.cooldown.disable-cooling", "disable-cooling"},
		About: "Gives a failed account no rest time; it is tried again at once."},
	{Name: "routing.transient_error_cooldown_ms", Kind: Integer, Unit: "ms", Default: 0, YAML: []string{"routing.cooldown.transient-error-cooldown-seconds", "transient-error-cooldown-seconds"}, YAMLSeconds: true,
		About: "Rest time after a server error or timeout that names none; 0 backs off from 1 second to 1 minute (2 seconds when a connection fails at once), -1 never rests.", Min: limit(-1), Max: limit(monthMS)},
	{Name: "routing.quota_response_mode", Kind: Text, Values: []string{route.QuotaUsageLimit, route.QuotaRetryable}, Default: route.QuotaUsageLimit,
		YAML:  []string{"routing.cooldown.quota-response-mode", "quota-cooldown-response-mode"},
		About: "When every account is out until a reset: usage-limit tells the tool when it resets, retryable sends a plain 429."},
	{Name: "routing.nonstream_keepalive_ms", Kind: Integer, Unit: "ms", Default: 15000,
		About: "How often a reply that is not streamed gets a blank line while pluxy works on it, except while an attempt another account could take over from is in flight; 0 sends none.", Min: limit(0), Max: limit(monthMS)},
	{Name: "routing.pause_provider_after", Kind: Integer, Default: 5,
		About: "Failures in a row at one provider after which pluxy pauses sending to it; 0 never pauses.", Min: limit(0)},
	{Name: "routing.max_provider_attempts", Kind: Integer, Default: 3,
		About: "Failed tries at one provider in a round before a request moves on; 0 is no limit.", Min: limit(0)},
	{Name: "routing.quota_refresh_ms", Kind: Integer, Unit: "ms", Default: 1800000,
		About: "How old an account's quota reading may get before pluxy reads it again; 0 never reads it.", Min: limit(0), Max: limit(monthMS)},
	{Name: "routing.explain", Kind: Boolean, Default: true,
		About: "Adds the X-Pluxy-* routing headers and the pluxy part of errors to replies."},
	{Name: "routing.timeouts.header_ms", Kind: Integer, Unit: "ms", Default: 60000,
		About: "Wait for a provider to start answering; 0 is no limit. Unset, a request waits longer when it is large, its provider answers only after thinking, or no other account can take it.", Min: limit(0), Max: limit(monthMS)},
	{Name: "routing.timeouts.idle_ms", Kind: Integer, Unit: "ms", Default: 300000,
		About: "Default longest pause while an answer comes in; 0 is no limit.", Min: limit(0), Max: limit(monthMS)},
	{Name: "routing.timeouts.total_ms", Kind: Integer, Unit: "ms", Default: 600000,
		About: "Default longest time for a whole answer; 0 is no limit.", Min: limit(0), Max: limit(monthMS)},
	{Name: "logs.to_file", Kind: Boolean, Default: false, YAML: []string{"observability.logs.logging-to-file", "logging-to-file"},
		About: "Also writes core's log to logs/main.log."},
	{Name: "logs.max_total_size_mb", Kind: Integer, Unit: "MB", Default: 0, YAML: []string{"observability.logs.logs-max-total-size-mb", "logs-max-total-size-mb"},
		About: "Most space the log files may take; 0 is no cap.", Min: limit(0), Max: limit(1 << 20)},
	{Name: "logs.request_log", Kind: Boolean, Default: false, YAML: []string{"observability.logs.request-log", "request-log"},
		About: "Writes every request and its reply to a file, not only the failed ones."},
	{Name: "logs.error_logs_max_files", Kind: Integer, Default: 10, YAML: []string{"observability.logs.error-logs-max-files", "error-logs-max-files"},
		About: "How many error logs are kept; 0 keeps all.", Min: limit(0), Max: limit(1000000)},
	{Name: "usage.enabled", Kind: Boolean, Default: true, YAML: []string{"observability.usage.usage-statistics-enabled", "usage-statistics-enabled"},
		About: "Keeps the usage record: requests, tokens and cost."},
	{Name: "usage.max_events", Kind: Integer, Default: usage.DefaultMaxEvents,
		About: "Most requests the usage record keeps in memory.", Min: limit(1), Max: limit(usage.MaxMaxEvents)},
	{Name: "usage.max_age_ms", Kind: Integer, Unit: "ms", Default: usage.DefaultMaxAge.Milliseconds(),
		About: "How long the usage record keeps a request in memory.", Min: limit(1), Max: limit(usage.MaxMaxAge.Milliseconds())},
	{Name: "usage.keep_days", Kind: Integer, Unit: "days", Default: usage.DefaultKeepDays,
		About: "Days of usage history kept on disk; 0 keeps everything.", Min: limit(0), Max: limit(usage.MaxKeepDays)},
	{Name: "models.catalogue_refresh", Kind: Boolean, Default: true,
		About: "Refreshes the models.dev catalogue of context sizes and prices once a day."},
	{Name: "models.prices", Kind: Object, Unit: "USD per million tokens", Default: map[string]any{}, write: writePrices,
		About: "Your own prices by model name: input and output, and optionally cache_read, cache_write and reasoning."},
	{Name: "update.check", Kind: Boolean, Default: true,
		About: "Checks once a day whether a newer pluxy release is out, and installs nothing until you ask."},
	{Name: "packages.update_check", Kind: Boolean, Default: false, YAML: []string{"packages.update_check"},
		About: "Checks registries once a day for package updates and revoked packages."},
	{Name: "packages.auto_update", Kind: Boolean, Default: false, YAML: []string{"packages.auto_update"},
		About: "Installs verified package updates after the daily check."},
	{Name: "drop_policy", Kind: Text, Values: []string{"report", "reject"}, Default: "report", YAML: []string{"drop_policy"},
		About: "When translating a request would drop part of it: report sends it and logs the loss, reject refuses it."},
	{Name: "token_count_estimate", Kind: Boolean, Default: true, YAML: []string{"token_count_estimate"},
		About: "Answers a token count with pluxy's own estimate when no account can count tokens for the model."},
	{Name: "proxy_url", Kind: Text, Default: "", YAML: []string{"requests.proxy-url", "proxy-url"}, write: writeProxyURL,
		About: "Outbound proxy of every account without its own: an http, https, socks5 or socks5h URL, or direct."},
	{Name: "trusted_proxies", Kind: List, Default: []string{}, YAML: []string{"server.trusted-proxies", "trusted-proxies"}, write: writeTrustedProxies,
		About: "IP addresses and CIDR ranges of proxies in front of pluxy, whose forwarded client address it believes."},
	{Name: "cors.allowed_origins", Kind: List, Default: []string{}, YAML: []string{"cors.allowed_origins"},
		About: "Web page origins (scheme://host[:port], or *) that may call the client API from a browser."},
	{Name: "tools.env", Kind: Object, Default: map[string]any{}, write: writeToolsEnv,
		About: "Environment variables that move where a coding tool keeps its settings (CODEX_HOME, CLAUDE_CONFIG_DIR, XDG_CONFIG_HOME, PI_CODING_AGENT_DIR, HERMES_HOME, GROK_HOME and the like), for a pluxy that does not see your shell."},
	{Name: "extensions.<id>.model_alias", Kind: List, Default: []any{}, write: writeModelAlias,
		About: "Other names for an extension's models, for each of its accounts: name, alias, and optionally fork, display_name and force_mapping."},
	{Name: "extensions.<id>.excluded_models", Kind: List, Default: []string{}, write: writeExcludedModels,
		About: "Model name patterns no account of the extension serves."},
	{Name: "payload", Kind: Object, Default: nil, YAML: []string{"requests.payload", "payload"}, write: writePayload,
		About: "Rules that set, fill in or remove fields of request bodies sent upstream: default, default-raw, override, override-raw and filter."},
	{Name: "management_allow_remote", Kind: Boolean, Default: false, YAML: []string{"management.allow-remote", "remote-management.allow-remote"},
		About: "Lets other computers use the management API and the web panel."},
	{Name: "listen", Kind: Text, Default: nil, Fixed: true, YAMLShown: "server.host and server.port", write: writeListen,
		About: "The address pluxy serves on, as host:port; 0.0.0.0 or an empty host serves every address. Used at once, unless another program handed pluxy its listener: then after a restart."},
	{Name: "tls.enable", Kind: Boolean, Default: false, Restart: true, YAML: []string{"server.tls.enable", "tls.enable"},
		About: "Serves listen over HTTPS; needs tls.cert and tls.key."},
	{Name: "tls.cert", Kind: Text, Default: "", Restart: true, YAML: []string{"server.tls.cert", "tls.cert"},
		About: "Certificate file for HTTPS (PEM), relative to the config file's folder."},
	{Name: "tls.key", Kind: Text, Default: "", Restart: true, YAML: []string{"server.tls.key", "tls.key"},
		About: "Private key file for HTTPS (PEM), relative to the config file's folder."},
}

var readOnly = []string{"hash", "from_this_computer", "listen_after_restart", "tls_after_restart"}

var renamed = map[string]string{
	"routing.session-affinity":                          "routing.session_affinity.enabled",
	"routing.session-affinity-ttl":                      "routing.session_affinity.ttl_ms, in milliseconds",
	"routing.force-model-prefix":                        "routing.force_model_prefix",
	"routing.retry.request-retry":                       "routing.request_retry",
	"routing.retry.max-retry-credentials":               "routing.max_accounts",
	"routing.retry.max-retry-interval":                  "routing.max_wait_ms, in milliseconds",
	"routing.cooldown.disable-cooling":                  "routing.disable_cooling",
	"routing.cooldown.transient-error-cooldown-seconds": "routing.transient_error_cooldown_ms, in milliseconds",
	"routing.cooldown.quota-response-mode":              "routing.quota_response_mode",
	"observability.logs.logging-to-file":                "logs.to_file",
	"observability.logs.logs-max-total-size-mb":         "logs.max_total_size_mb",
	"observability.logs.request-log":                    "logs.request_log",
	"observability.logs.error-logs-max-files":           "logs.error_logs_max_files",
	"observability.usage.usage-statistics-enabled":      "usage.enabled",
	"observability.usage.keep_days":                     "usage.keep_days",
	"proxy-url":                                         "proxy_url",
	"trusted-proxies":                                   "trusted_proxies",
	"model_names":                                       "extensions.<id>.model_alias and extensions.<id>.excluded_models",
}

func matches(pattern, path []string) bool {
	if len(pattern) != len(path) {
		return false
	}
	for i, p := range pattern {
		if p != path[i] && p != anyExtension {
			return false
		}
	}
	return true
}

func leafAt(path []string) *Setting {
	for _, s := range Settings {
		if matches(s.path(), path) {
			return s
		}
	}
	return nil
}

func under(path []string) []*Setting {
	var out []*Setting
	for _, s := range Settings {
		p := s.path()
		if len(p) > len(path) && matches(p[:len(path)], path) {
			out = append(out, s)
		}
	}
	return out
}

func ParseSettings(body []byte) ([]Change, error) {
	var top map[string]json.RawMessage
	if err := json.Unmarshal(body, &top); err != nil || top == nil {
		return nil, fmt.Errorf("%w: send the settings as one JSON object, such as {\"routing\": {\"strategy\": \"fill-first\"}}", ErrInvalid)
	}
	var changes []Change
	var unknown []string
	var walk func(path []string, obj map[string]json.RawMessage) error
	walk = func(path []string, obj map[string]json.RawMessage) error {
		for _, k := range sortedKeys(obj) {
			p := append(slices.Clone(path), k)
			raw := obj[k]
			null := isJSONNull(raw)
			if len(path) == 0 && slices.Contains(readOnly, k) {
				return fmt.Errorf("%w: %s is shown by GET /settings and cannot be changed", ErrInvalid, k)
			}
			if len(p) == 2 && p[0] == extensionsKey && !protocol.ValidPackageID(k) {
				return fmt.Errorf("%w: extensions[%q]: %q is not a package ID of the form publisher/name", ErrInvalid, k, k)
			}
			if s := leafAt(p); s != nil {
				c := Change{Setting: s, Path: p}
				if !null {
					c.Value = raw
				}
				changes = append(changes, c)
				continue
			}
			inside := under(p)
			if len(inside) == 0 {
				unknown = append(unknown, firstName(p, raw))
				continue
			}
			if null {
				if slices.Contains(inside[0].path(), anyExtension) && len(p) < 2 {
					return fmt.Errorf("%w: extensions takes an object keyed by package ID, not null", ErrInvalid)
				}
				for _, s := range inside {
					sp := s.path()
					copy(sp, p)
					changes = append(changes, Change{Setting: s, Path: sp})
				}
				continue
			}
			var inner map[string]json.RawMessage
			if json.Unmarshal(raw, &inner) != nil || inner == nil {
				names := make([]string, 0, len(inside))
				for _, s := range inside {
					names = append(names, s.Name)
				}
				return fmt.Errorf("%w: %s is a group of settings (%s); give an object, or null to put them all back to their defaults", ErrInvalid, strings.Join(p, "."), strings.Join(names, ", "))
			}
			if err := walk(p, inner); err != nil {
				return err
			}
		}
		return nil
	}
	if err := walk(nil, top); err != nil {
		return nil, err
	}
	if len(unknown) > 0 {
		return nil, fmt.Errorf("%w: %s", ErrInvalid, UnknownSettings(unknown))
	}
	return changes, nil
}

func firstName(path []string, raw json.RawMessage) string {
	for {
		var obj map[string]json.RawMessage
		if json.Unmarshal(raw, &obj) != nil || len(obj) == 0 {
			return strings.Join(path, ".")
		}
		k := sortedKeys(obj)[0]
		path, raw = append(path, k), obj[k]
	}
}

func sortedKeys(m map[string]json.RawMessage) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	return keys
}

func isJSONNull(raw json.RawMessage) bool { return string(bytes.TrimSpace(raw)) == "null" }

func UnknownSettings(names []string) string {
	parts := make([]string, 0, len(names))
	for _, n := range names {
		parts = append(parts, unknownSetting(n))
	}
	return strings.Join(parts, "; ") + " (pluxy settings list shows every setting)"
}

func unknownSetting(name string) string {
	if now, ok := renamed[name]; ok {
		return fmt.Sprintf("there is no setting %q: it is now %s", name, now)
	}
	if s := settingNamed(name); s != nil && !strings.Contains(name, anyExtension) {
		return fmt.Sprintf("%q is a setting's name, but a body nests its settings: send %s", name, nestedBody(s.path()))
	}
	close := Suggest(name)
	if len(close) == 0 {
		return fmt.Sprintf("there is no setting %q", name)
	}
	return fmt.Sprintf("there is no setting %q: did you mean %s?", name, orList(close))
}

func settingNamed(name string) *Setting {
	for _, s := range Settings {
		if s.Name == name {
			return s
		}
	}
	return nil
}

func nestedBody(path []string) string {
	var b strings.Builder
	for _, k := range path {
		fmt.Fprintf(&b, "{%q: ", k)
	}
	b.WriteString("<value>")
	b.WriteString(strings.Repeat("}", len(path)))
	return b.String()
}

func orList(items []string) string {
	if len(items) == 1 {
		return items[0]
	}
	return strings.Join(items[:len(items)-1], ", ") + " or " + items[len(items)-1]
}

func Suggest(name string) []string {
	want := strings.ToLower(strings.ReplaceAll(strings.TrimSpace(name), "-", "_"))
	if now, ok := renamed[name]; ok {
		return []string{strings.SplitN(now, ",", 2)[0]}
	}
	if now, ok := renamed[strings.ReplaceAll(want, "_", "-")]; ok {
		return []string{strings.SplitN(now, ",", 2)[0]}
	}
	leaf := want[strings.LastIndex(want, ".")+1:]
	type scored struct {
		name  string
		score int
	}
	var found []scored
	for _, s := range Settings {
		cand := s.Name
		candLeaf := cand[strings.LastIndex(cand, ".")+1:]
		whole := distance(want, cand)
		part := distance(leaf, candLeaf)
		score := -1
		switch {
		case whole <= max(2, len(want)/5):
			score = whole
		case len(leaf) >= 3 && part <= max(1, len(leaf)/4):
			score = 10 + part
		case len(leaf) >= 4 && (strings.Contains(candLeaf, leaf) || strings.Contains(leaf, candLeaf) && len(candLeaf) >= 4):
			score = 20 + abs(len(candLeaf)-len(leaf))
		}
		if score >= 0 {
			found = append(found, scored{cand, score})
		}
	}
	slices.SortStableFunc(found, func(a, b scored) int { return a.score - b.score })
	var out []string
	for _, f := range found {
		if len(out) == 3 {
			break
		}
		out = append(out, f.name)
	}
	return out
}

func abs(n int) int {
	if n < 0 {
		return -n
	}
	return n
}

func distance(a, b string) int {
	prev := make([]int, len(b)+1)
	cur := make([]int, len(b)+1)
	for j := range prev {
		prev[j] = j
	}
	for i := 1; i <= len(a); i++ {
		cur[0] = i
		for j := 1; j <= len(b); j++ {
			cost := 1
			if a[i-1] == b[j-1] {
				cost = 0
			}
			cur[j] = min(prev[j]+1, cur[j-1]+1, prev[j-1]+cost)
		}
		prev, cur = cur, prev
	}
	return prev[len(b)]
}

func (d *Doc) ApplySettings(changes []Change) error {
	order := func(c Change) int { return slices.Index(Settings, c.Setting) }
	sorted := slices.Clone(changes)
	slices.SortStableFunc(sorted, func(a, b Change) int { return order(a) - order(b) })
	for _, c := range sorted {
		if err := d.applySetting(c); err != nil {
			return err
		}
	}
	return nil
}

func (d *Doc) applySetting(c Change) error {
	s := c.Setting
	if c.reset() {
		if s.Fixed {
			return fmt.Errorf("%w: %s has no default to go back to; give a value", ErrInvalid, c.Name())
		}
		d.resetSetting(c)
		return nil
	}
	if err := checkKind(c); err != nil {
		return err
	}
	if s.write != nil {
		return s.write(d, c)
	}
	return d.writeValue(c)
}

func (d *Doc) yamlPath(c Change) ([]string, error) {
	s := c.Setting
	if len(s.YAML) == 0 {
		return nil, fmt.Errorf("%w: a config.yaml has no key for %s; only pluxy's JSON config can hold it", ErrYAMLConflict, c.Name())
	}
	v8 := strings.Split(s.YAML[0], ".")
	if len(s.YAML) == 1 || d.Get(v8...) != nil {
		return v8, nil
	}
	old := strings.Split(s.YAML[1], ".")
	if d.Get(old...) != nil {
		return old, nil
	}
	if len(old) > 1 && d.Get(old[:len(old)-1]...) != nil && d.Get(v8[:len(v8)-1]...) == nil {
		return old, nil
	}
	return v8, nil
}

func (d *Doc) settingPath(c Change) ([]string, error) {
	if d.YAML {
		return d.yamlPath(c)
	}
	return c.Path, nil
}

func (d *Doc) resetSetting(c Change) {
	if d.YAML {
		for _, p := range c.Setting.YAML {
			d.Delete(strings.Split(p, ".")...)
		}
		return
	}
	d.Delete(c.Path...)
	if c.Path[0] == extensionsKey {
		d.pruneEmptyExtension(c.Path[1])
		return
	}
	for n := len(c.Path) - 1; n > 0; n-- {
		if m := d.Get(c.Path[:n]...); m == nil || m.Kind != yaml.MappingNode || len(m.Content) > 0 {
			return
		}
		d.Delete(c.Path[:n]...)
	}
}

func shown(raw json.RawMessage) string {
	s := string(bytes.TrimSpace(raw))
	if len(s) > 40 {
		s = s[:37] + "..."
	}
	return s
}

func unitWords(unit string) string {
	switch unit {
	case "ms":
		return "milliseconds"
	case "MB":
		return "megabytes"
	}
	return unit
}

func checkKind(c Change) error {
	s := c.Setting
	raw := bytes.TrimSpace(c.Value)
	var ok bool
	var want string
	switch s.Kind {
	case Boolean:
		ok, want = string(raw) == "true" || string(raw) == "false", "true or false"
	case Integer:
		want = "a whole number"
		if s.Unit != "" {
			want += " of " + unitWords(s.Unit)
		}
		var f float64
		ok = json.Unmarshal(raw, &f) == nil && f == math.Trunc(f) && math.Abs(f) < 1<<53
	case Text:
		var v string
		ok, want = json.Unmarshal(raw, &v) == nil, "text"
		if len(s.Values) > 0 {
			want = orList(s.Values)
		}
	case List:
		ok, want = len(raw) > 0 && raw[0] == '[', "a list"
	case Object:
		ok, want = len(raw) > 0 && raw[0] == '{', "an object"
	}
	if !ok {
		return fmt.Errorf("%w: %s takes %s, not %s", ErrInvalid, c.Name(), want, shown(raw))
	}
	return nil
}

func (s *Setting) checkRange(name string, n int64) error {
	if (s.Min == nil || n >= *s.Min) && (s.Max == nil || n <= *s.Max) {
		return nil
	}
	unit := ""
	if s.Unit != "" {
		unit = " " + unitWords(s.Unit)
	}
	switch {
	case s.Max == nil:
		return fmt.Errorf("%w: %s must be %d or more", ErrInvalid, name, *s.Min)
	case s.Unit == "ms" && *s.Max == monthMS:
		return fmt.Errorf("%w: %s must be between %d and %d%s (30 days)", ErrInvalid, name, *s.Min, *s.Max, unit)
	default:
		return fmt.Errorf("%w: %s must be between %d and %d%s", ErrInvalid, name, *s.Min, *s.Max, unit)
	}
}

func (c Change) integer() (int64, error) {
	var f float64
	if err := json.Unmarshal(c.Value, &f); err != nil {
		return 0, fmt.Errorf("%w: %s: %v", ErrInvalid, c.Name(), err)
	}
	n := int64(f)
	return n, c.Setting.checkRange(c.Name(), n)
}

func (c Change) text() string {
	var v string
	_ = json.Unmarshal(c.Value, &v)
	return strings.TrimSpace(v)
}

func (c Change) strings() ([]string, error) {
	var items []string
	if err := json.Unmarshal(c.Value, &items); err != nil {
		return nil, fmt.Errorf("%w: %s takes a list of text, not %s", ErrInvalid, c.Name(), shown(c.Value))
	}
	return items, nil
}

func (d *Doc) writeValue(c Change) error {
	s := c.Setting
	path, err := d.settingPath(c)
	if err != nil {
		return err
	}
	var node *yaml.Node
	switch s.Kind {
	case Boolean:
		node = Bool(string(bytes.TrimSpace(c.Value)) == "true")
	case Integer:
		n, err := c.integer()
		if err != nil {
			return err
		}
		if d.YAML && s.YAMLSeconds && n > 0 {
			if n%1000 != 0 {
				return fmt.Errorf("%w: %s %d is not whole seconds, which is all a config.yaml can hold", ErrYAMLConflict, c.Name(), n)
			}
			n /= 1000
		}
		node = Int(n)
	case Text:
		v := c.text()
		if len(s.Values) > 0 {
			v = strings.ToLower(v)
			if !slices.Contains(s.Values, v) {
				return fmt.Errorf("%w: %s takes %s, not %s", ErrInvalid, c.Name(), orList(s.Values), shown(c.Value))
			}
		}
		node = String(v)
	case List:
		items, err := c.strings()
		if err != nil {
			return err
		}
		if len(items) == 0 {
			d.Delete(path...)
			return nil
		}
		node = stringList(items)
	default:
		return fmt.Errorf("%w: %s cannot be written here", ErrInvalid, c.Name())
	}
	return d.Set(node, path...)
}

func stringList(items []string) *yaml.Node {
	nodes := make([]*yaml.Node, 0, len(items))
	for _, s := range items {
		nodes = append(nodes, String(strings.TrimSpace(s)))
	}
	return &yaml.Node{Kind: yaml.SequenceNode, Tag: "!!seq", Content: nodes}
}

func writeStrategy(d *Doc, c Change) error {
	s := c.text()
	if !slices.Contains(route.Strategies, s) && !route.ExtensionStrategy(s) {
		return fmt.Errorf("%w: routing.strategy %s: use %s, or a package's strategy as <package>/<strategy> (pluxy strategy list shows them)", ErrInvalid, shown(c.Value), strings.Join(route.Strategies, ", "))
	}
	if d.YAML && s == route.StrategyWeighted {
		s = "weighted-round-robin"
	}
	return d.Set(String(s), "routing", "strategy")
}

func writeAffinityTTL(d *Doc, c Change) error {
	ms, err := c.integer()
	if err != nil {
		return err
	}
	if d.YAML {
		return d.Set(String(durationText(time.Duration(ms)*time.Millisecond)), "routing", "session-affinity-ttl")
	}
	if en := d.Get("routing", "session_affinity", "enabled"); en != nil && en.Kind == yaml.ScalarNode && en.Value == "false" {
		return fmt.Errorf("%w: routing.session_affinity.ttl_ms needs routing.session_affinity.enabled on", ErrInvalid)
	}
	return d.Set(Int(ms), "routing", "session_affinity", "ttl_ms")
}

func durationText(d time.Duration) string {
	s := d.String()
	if strings.HasSuffix(s, "m0s") {
		s = strings.TrimSuffix(s, "0s")
	}
	if strings.HasSuffix(s, "h0m") {
		s = strings.TrimSuffix(s, "0m")
	}
	return s
}

func writeProxyURL(d *Doc, c Change) error {
	s := c.text()
	if err := proxyurl.Check("proxy_url", s); err != nil {
		return fmt.Errorf("%w: %v", ErrInvalid, err)
	}
	if s == "" {
		d.resetSetting(Change{Setting: c.Setting, Path: c.Path})
		return nil
	}
	path, err := d.settingPath(c)
	if err != nil {
		return err
	}
	return d.Set(String(s), path...)
}

func writeTrustedProxies(d *Doc, c Change) error {
	items, err := c.strings()
	if err != nil {
		return err
	}
	for i, raw := range items {
		s := strings.TrimSpace(raw)
		if _, err := netip.ParsePrefix(s); err != nil {
			if a, aerr := netip.ParseAddr(s); aerr != nil || a.Zone() != "" {
				return fmt.Errorf("%w: trusted_proxies[%d] %q is not an IP address or a CIDR range", ErrInvalid, i, raw)
			}
		}
	}
	if len(items) == 0 {
		d.resetSetting(Change{Setting: c.Setting, Path: c.Path})
		return nil
	}
	return d.writeValue(c)
}

func writeListen(d *Doc, c Change) error { return d.applyListen(c.text()) }

func writePayload(d *Doc, c Change) error { return d.applyPayload(c.Value) }

func writePrices(d *Doc, c Change) error {
	if d.YAML {
		return fmt.Errorf("%w: a config.yaml has no key for models.prices; only pluxy's JSON config can hold it", ErrYAMLConflict)
	}
	return d.applyPrices(c.Value)
}

func writeToolsEnv(d *Doc, c Change) error { return d.applyToolsEnv(c.Value) }

func extensionOnly(d *Doc, c Change) error {
	if d.YAML {
		return fmt.Errorf("%w: a config.yaml keeps model aliases and excluded models under oauth.model-alias and oauth.excluded-models, keyed by CLIProxyAPI's channel names; edit them in config.yaml", ErrYAMLConflict)
	}
	return nil
}

func writeModelAlias(d *Doc, c Change) error {
	if err := extensionOnly(d, c); err != nil {
		return err
	}
	var aliases []route.ModelAlias
	dec := json.NewDecoder(bytes.NewReader(c.Value))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&aliases); err != nil {
		return fmt.Errorf("%w: %s: each entry takes name, alias, and optionally fork, display_name and force_mapping (%v)", ErrInvalid, c.Name(), err)
	}
	for i, r := range aliases {
		if strings.TrimSpace(r.Name) == "" || strings.TrimSpace(r.Alias) == "" {
			return fmt.Errorf("%w: %s[%d] needs a name and an alias", ErrInvalid, c.Name(), i)
		}
	}
	id := c.Path[1]
	if len(aliases) == 0 {
		d.Delete(extensionsKey, id, "model_alias")
		d.pruneEmptyExtension(id)
		return nil
	}
	b, err := json.Marshal(aliases)
	if err != nil {
		return fmt.Errorf("%w: %s: %v", ErrInvalid, c.Name(), err)
	}
	var n yaml.Node
	if err := yaml.Unmarshal(b, &n); err != nil || n.Kind != yaml.DocumentNode || len(n.Content) != 1 {
		return fmt.Errorf("%w: %s: %v", ErrInvalid, c.Name(), err)
	}
	return d.Set(n.Content[0], extensionsKey, id, "model_alias")
}

func writeExcludedModels(d *Doc, c Change) error {
	if err := extensionOnly(d, c); err != nil {
		return err
	}
	items, err := c.strings()
	if err != nil {
		return err
	}
	id := c.Path[1]
	if len(items) == 0 {
		d.Delete(extensionsKey, id, "excluded_models")
		d.pruneEmptyExtension(id)
		return nil
	}
	return d.Set(stringList(items), extensionsKey, id, "excluded_models")
}
