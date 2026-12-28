package server

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/stdotwork/pluxy/internal/cred"
	"github.com/stdotwork/pluxy/internal/proxyurl"
	"github.com/stdotwork/pluxy/internal/route"
	"github.com/stdotwork/pluxy/internal/upheader"
	"github.com/stdotwork/pluxy/sdk/protocol"
)

var errSettingsChanged = errors.New("this account or its settings changed. Review the account again before saving")

func (m *Management) settingsRevision(fields ...any) string {
	if m.Redactor == nil {
		return ""
	}
	b, err := json.Marshal(fields)
	if err != nil {
		return ""
	}
	return m.Redactor.ID("account settings\x00" + string(b))
}

func (m *Management) storedRevision(r cred.Record) string {
	return m.settingsRevision("stored", r.SettingsVersion, r.ID, r.Extension, r.SignInID(), r.Credential.Kind,
		r.Home, r.HomeID, r.ToHome, r.ToHomeChosen, r.Moving, r.Label, r.Named, r.Account)
}

func (m *Management) configRevision(cfg *Config, a route.Account) string {
	return m.settingsRevision("config", cfg.accountEdits[a.ID].settings, a.Extension, a)
}

func (m *Management) configIdentity(cfg *Config, a route.Account, shown json.RawMessage) string {
	var secrets []string
	if len(shown) > 0 {
		placeholders(m.Redactor.IsPlaceholder, shown, func(s string) { secrets = append(secrets, s) })
		slices.Sort(secrets)
	}
	return m.settingsRevision("config identity", cfg.accountEdits[a.ID].identity, a.ID, a.Extension, a.Credential, upheader.Secrets(a.Headers), secrets)
}

var errPauseChanged = fmt.Errorf("%w: this account or its pause changed. Read the account again before changing it", cred.ErrConflict)

func (m *Management) storedPauseRevision(r cred.Record) string {
	return m.settingsRevision("stored pause", r.ID, r.SignInID(), r.Home, r.HomeID, r.Pause())
}

func (m *Management) turnConfigured(cfg *Config, a route.Account, turn cred.Switch, revision string) (cred.Switch, error) {
	var check func(cred.Switch) error
	if revision != "" {
		if m.ConfigLock != nil {
			m.ConfigLock.Lock()
			defer m.ConfigLock.Unlock()
		}
		if m.cfg() != cfg {
			return cred.Switch{}, errPauseChanged
		}
		shown, _ := m.shownSettings(a)
		identity := m.configIdentity(cfg, a, shown)
		check = func(current cred.Switch) error {
			if revision != m.settingsRevision("config pause", identity, current) {
				return errPauseChanged
			}
			return nil
		}
	}
	return m.TurnOff(a.ID, turn, check)
}

func (m *Management) editStoredAccount(id, revision, pauseRevision string, change func(*route.Account, cred.Record) error, turn *cred.Switch, label *string) (cred.Record, cred.Record, error) {
	var check func(cred.Record) error
	if revision != "" || pauseRevision != "" {
		if m.ConfigLock != nil {
			m.ConfigLock.Lock()
			defer m.ConfigLock.Unlock()
		}
		check = func(current cred.Record) error {
			if pauseRevision != "" {
				if m.creds.ConfigTaken(id) || pauseRevision != m.storedPauseRevision(current) {
					return errPauseChanged
				}
				return nil
			}
			if m.creds.ConfigTaken(id) || revision != m.storedRevision(current) {
				return errSettingsChanged
			}
			return nil
		}
	}
	return m.creds.UpdateAccount(id, check, change, turn, label)
}

type AccountSettings struct {
	Account        string             `json:"account"`
	Extension      string             `json:"extension"`
	Added          time.Time          `json:"added"`
	Label          string             `json:"label,omitempty"`
	Disabled       bool               `json:"disabled,omitempty"`
	DisabledUntil  *time.Time         `json:"disabled_until,omitempty"`
	Priority       int                `json:"priority,omitempty"`
	Weight         *int               `json:"weight,omitempty"`
	QuotaOnly      bool               `json:"quota_only,omitempty"`
	SpendPaidUsage bool               `json:"spend_paid_usage,omitempty"`
	OnlyFor        []string           `json:"only_for,omitempty"`
	NotFor         []string           `json:"not_for,omitempty"`
	DisableCooling *bool              `json:"disable_cooling,omitempty"`
	MaxConcurrency int                `json:"max_concurrency,omitempty"`
	RequestRetry   *int               `json:"request_retry,omitempty"`
	Prefix         string             `json:"prefix,omitempty"`
	Models         []route.ModelEntry `json:"models,omitempty"`
	ExcludedModels []string           `json:"excluded_models,omitempty"`
	ModelAlias     []route.ModelAlias `json:"model_alias,omitempty"`
	ProxyURL       string             `json:"proxy_url,omitempty"`
	ProxyLogin     bool               `json:"proxy_login,omitempty"`
	Headers        map[string]string  `json:"headers,omitempty"`
	Timeouts       *protocol.Timeouts `json:"timeouts,omitempty"`
	Settings       json.RawMessage    `json:"settings,omitempty"`
}

func (m *Management) AccountSettings(r cred.Record) (AccountSettings, error) {
	a := r.Account
	s := AccountSettings{Account: r.ID, Extension: r.Extension, Added: r.CreatedAt.UTC(), Disabled: r.Disabled, DisabledUntil: r.OffUntil,
		Priority: a.Priority, Weight: a.Weight, QuotaOnly: a.QuotaOnly, SpendPaidUsage: a.SpendPaidUsage, OnlyFor: a.OnlyFor, NotFor: a.NotFor,
		DisableCooling: a.DisableCooling, MaxConcurrency: a.MaxConcurrency, RequestRetry: a.RequestRetry, Prefix: a.Prefix,
		Models: a.Models, ExcludedModels: a.ExcludedModels, ModelAlias: a.ModelAlias, Timeouts: a.Timeouts,
		ProxyURL: proxyurl.Redact(a.ProxyURL), ProxyLogin: len(proxyurl.Password(a.ProxyURL)) > 0}
	if r.Named {
		s.Label = r.Label
	}
	if len(a.Headers) == 0 && len(a.Settings) == 0 {
		return s, nil
	}
	if m.Redactor == nil {
		return AccountSettings{}, errors.New("core set no redactor for an account's headers and settings")
	}
	s.Headers = m.Redactor.Headers(a.Headers)
	if len(a.Settings) > 0 {
		red, err := m.Redactor.RedactSettings(a.Settings)
		if err != nil {
			return AccountSettings{}, fmt.Errorf("its settings cannot be kept with their secrets hidden: %w", err)
		}
		if s.Settings, err = canonicalJSON(red); err != nil {
			return AccountSettings{}, fmt.Errorf("its settings cannot be read: %w", err)
		}
	}
	return s, nil
}

func (m *Management) KeptAccount(id string) (json.RawMessage, bool) {
	if _, ok := configured(m.cfg(), id); ok {
		return nil, false
	}
	rec, ok := m.creds.Record(id)
	if !ok {
		return nil, false
	}
	b, err := m.KeptRecord(rec)
	return b, err == nil
}

func (m *Management) KeptRecord(rec cred.Record) (json.RawMessage, error) {
	s, err := m.AccountSettings(rec)
	if err != nil {
		return nil, err
	}
	return json.Marshal(s)
}

func (m *Management) accountChanged(r *http.Request, before, after cred.Record) {
	if m.AccountChanged != nil {
		m.AccountChanged(r, before, after)
	}
}

type NotPutBack struct{ Reason string }

func (e *NotPutBack) Error() string { return e.Reason }

func goneError(id string) error {
	return &NotPutBack{fmt.Sprintf("account %q was removed after this revision was kept, so nothing was put back", id)}
}

func (m *Management) movedError(id string, a route.Account, c protocol.Credential) error {
	secrets := len(upheader.Secrets(a.Headers)) > 0 || m.Redactor != nil && m.Redactor.HoldsSecrets(a.Settings)
	how := fmt.Sprintf("to move it, change the address with pluxy account set %s and write its secret headers and settings out again in the same command", id)
	switch {
	case boundToAddress(&c):
		how = "its key is bound by its provider to the address it was added at, so to move it, remove the account and add it again at the new address"
	case c.Kind == protocol.CredentialAPIKey && holdsSecret(&c) && secrets:
		how = fmt.Sprintf("to move it, give the new address, the key and its secret headers and settings written out again in one command: pluxy account set %s with the new address, those headers and settings, and api_key=-", id)
	case c.Kind == protocol.CredentialAPIKey && holdsSecret(&c):
		how = fmt.Sprintf("to move it, give the new address and the key again in one command: pluxy account set %s with the new address and api_key=-", id)
	case holdsSecret(&c):
		how = "its sign-in does not move, so to move it, remove the account and sign in again at the new address"
	}
	return &NotPutBack{fmt.Sprintf("account %q was not put back: this revision has another address (base_url or proxy_url), and a restore never takes the account's key, sign-in or other secrets to another address; %s", id, how)}
}

func (m *Management) AccountGone(kept AccountSettings) bool {
	if _, ok := configured(m.cfg(), kept.Account); ok {
		return true
	}
	cur, ok := m.creds.Record(kept.Account)
	return !ok || !cur.CreatedAt.Equal(kept.Added)
}

func (m *Management) RestoreAccountSettings(kept AccountSettings, check func(now AccountSettings) error) (before, after cred.Record, notes []string, err error) {
	id := kept.Account
	if _, ok := configured(m.cfg(), id); ok {
		return before, after, nil, &NotPutBack{fmt.Sprintf("account %q is set in the config file now, so its settings go back with a config revision", id)}
	}
	cur, ok := m.creds.Record(id)
	if !ok {
		return before, after, nil, goneError(id)
	}
	same := func(rec cred.Record) error {
		if !rec.CreatedAt.Equal(kept.Added) {
			return goneError(id)
		}
		if check != nil {
			return m.checkSettings(rec, check)
		}
		return nil
	}
	label, turn := kept.Label, cred.Switch{Off: kept.Disabled, Until: kept.DisabledUntil}
	if cur.Home != "" {
		before, after, err = m.creds.UpdateAccount(id, same, nil, &turn, nil)
		if err != nil {
			return before, after, nil, err
		}
		return before, after, []string{"it is lent by its home, which keeps its other settings, so only whether it is turned off went back"}, nil
	}
	change := func(a *route.Account, rec cred.Record) error {
		was := cloneAccount(*a)
		notes = m.restoreAccount(a, kept)
		if m.movedSecrets(was, *a, &rec.Credential, storedAccount, map[string]json.RawMessage{}) != nil {
			return m.movedError(id, was, rec.Credential)
		}
		return nil
	}
	before, after, err = m.creds.UpdateAccount(id, same, change, &turn, &label)
	if errors.Is(err, cred.ErrNotFound) {
		err = goneError(id)
	}
	return before, after, notes, err
}

func (m *Management) checkSettings(rec cred.Record, check func(AccountSettings) error) error {
	now, err := m.AccountSettings(rec)
	if err != nil {
		return err
	}
	return check(now)
}

func (m *Management) restoreAccount(a *route.Account, kept AccountSettings) []string {
	a.Priority, a.Weight, a.QuotaOnly, a.SpendPaidUsage = kept.Priority, kept.Weight, kept.QuotaOnly, kept.SpendPaidUsage
	a.OnlyFor, a.NotFor = kept.OnlyFor, kept.NotFor
	a.DisableCooling, a.MaxConcurrency, a.RequestRetry, a.Prefix = kept.DisableCooling, kept.MaxConcurrency, kept.RequestRetry, kept.Prefix
	a.Models, a.ExcludedModels, a.ModelAlias, a.Timeouts = kept.Models, kept.ExcludedModels, kept.ModelAlias, kept.Timeouts
	var notes []string
	shown, login := proxyurl.Redact(a.ProxyURL), len(proxyurl.Password(a.ProxyURL)) > 0
	switch {
	case kept.ProxyURL == shown && kept.ProxyLogin == login:
	case kept.ProxyLogin || login:
		notes = append(notes, "proxy_url holds a password, so it stays as it is now")
	default:
		a.ProxyURL = kept.ProxyURL
	}
	var headerNotes []string
	a.Headers, headerNotes = m.restoredHeaders(kept.Headers, a.Headers)
	notes = append(notes, headerNotes...)
	var settingNotes []string
	a.Settings, settingNotes = m.restoredSettings(kept.Settings, a.Settings)
	return append(notes, settingNotes...)
}

func (m *Management) restoredHeaders(kept, cur map[string]string) (map[string]string, []string) {
	var out map[string]string
	put := func(k, v string) {
		if out == nil {
			out = map[string]string{}
		}
		out[k] = v
	}
	var notes []string
	for _, k := range slices.Sorted(maps.Keys(kept)) {
		switch _, now := cur[k]; {
		case upheader.Secret(k) && !now:
			notes = append(notes, fmt.Sprintf("header %s held a secret that is not there now, so it stays out", k))
		case upheader.Secret(k):
		case m.Redactor != nil && m.Redactor.IsPlaceholder(kept[k]):
			notes = append(notes, fmt.Sprintf("header %s holds a redacted value, so it stays out", k))
		default:
			put(k, kept[k])
		}
	}
	for k, v := range cur {
		if upheader.Secret(k) {
			put(k, v)
		}
	}
	return out, notes
}

const settingsStay = "settings hold secrets that cannot be kept apart from the rest, so they stay as they are now"

func (m *Management) restoredSettings(kept, cur json.RawMessage) (json.RawMessage, []string) {
	if len(kept) == 0 && len(cur) == 0 {
		return nil, nil
	}
	if m.Redactor == nil {
		return cur, []string{settingsStay}
	}
	keptValue, err := decodeJSON(kept)
	if err != nil {
		return cur, []string{"the kept settings cannot be read, so they stay as they are now"}
	}
	if len(cur) == 0 {
		var notes []string
		out, _ := placeSecrets(m.Redactor.IsPlaceholder, keptValue, nil, &notes)
		b, err := encodeSettings(out)
		if err != nil {
			return cur, []string{"the kept settings cannot be written, so they stay as they are now"}
		}
		return b, notes
	}
	red, err := m.Redactor.RedactSettings(cur)
	if err != nil {
		return cur, []string{settingsStay}
	}
	redValue, err := decodeJSON(red)
	if err != nil {
		return cur, []string{settingsStay}
	}
	curValue, err := decodeJSON(cur)
	if err != nil {
		return cur, []string{settingsStay}
	}
	var leaves []secretLeaf
	if !secretLeaves(m.Redactor.IsPlaceholder, redValue, curValue, nil, &leaves) {
		return cur, []string{settingsStay}
	}
	var notes []string
	out, ok := placeSecrets(m.Redactor.IsPlaceholder, keptValue, leaves, &notes)
	if !ok {
		return cur, []string{settingsStay}
	}
	b, err := encodeSettings(out)
	if err != nil || !m.keepsEverySecret(b, red) {
		return cur, []string{settingsStay}
	}
	return b, notes
}

func (m *Management) keepsEverySecret(b, curRed json.RawMessage) bool {
	ok := true
	placeholders(m.Redactor.IsPlaceholder, b, func(string) { ok = false })
	if !ok {
		return false
	}
	have := map[string]int{}
	if len(b) > 0 {
		red, err := m.Redactor.RedactSettings(b)
		if err != nil {
			return false
		}
		placeholders(m.Redactor.IsPlaceholder, red, func(p string) { have[p]++ })
	}
	placeholders(m.Redactor.IsPlaceholder, curRed, func(p string) {
		have[p]--
		if have[p] < 0 {
			ok = false
		}
	})
	return ok
}

func placeholders(isPlaceholder func(string) bool, b json.RawMessage, f func(string)) {
	v, err := decodeJSON(b)
	if err != nil {
		return
	}
	var walk func(any)
	walk = func(v any) {
		switch t := v.(type) {
		case map[string]any:
			for _, c := range t {
				walk(c)
			}
		case []any:
			for _, c := range t {
				walk(c)
			}
		case string:
			if isPlaceholder(t) {
				f(strings.TrimSpace(t))
			}
		}
	}
	walk(v)
}

type secretLeaf struct {
	path  []any
	value any
}

func pathKey(path []any) string {
	b, _ := json.Marshal(path)
	return string(b)
}

func secretLeaves(isPlaceholder func(string) bool, red, raw any, at []any, out *[]secretLeaf) bool {
	switch r := red.(type) {
	case map[string]any:
		v, ok := raw.(map[string]any)
		if !ok || len(v) != len(r) {
			return false
		}
		for k, c := range r {
			rc, ok := v[k]
			if !ok || !secretLeaves(isPlaceholder, c, rc, append(slices.Clone(at), k), out) {
				return false
			}
		}
	case []any:
		v, ok := raw.([]any)
		if !ok || len(v) != len(r) {
			return false
		}
		for i, c := range r {
			if !secretLeaves(isPlaceholder, c, v[i], append(slices.Clone(at), i), out) {
				return false
			}
		}
	case string:
		if isPlaceholder(r) {
			*out = append(*out, secretLeaf{path: at, value: raw})
		}
	}
	return true
}

func placeSecrets(isPlaceholder func(string) bool, kept any, leaves []secretLeaf, notes *[]string) (any, bool) {
	now := map[string]any{}
	for _, l := range leaves {
		now[pathKey(l.path)] = l.value
	}
	placed := map[string]bool{}
	type dropped struct{}
	var walk func(v any, at []any) (any, bool)
	walk = func(v any, at []any) (any, bool) {
		switch t := v.(type) {
		case map[string]any:
			out := map[string]any{}
			lostAny := false
			for _, k := range slices.Sorted(maps.Keys(t)) {
				c, lost := walk(t[k], append(slices.Clone(at), k))
				lostAny = lostAny || lost
				if _, gone := c.(dropped); !gone {
					out[k] = c
				}
			}
			return out, lostAny
		case []any:
			out := make([]any, 0, len(t))
			noted := len(*notes)
			for i, c := range t {
				c, lost := walk(c, append(slices.Clone(at), i))
				if lost {
					*notes = append((*notes)[:noted], fmt.Sprintf("setting %s held a secret in a list that is not there now, so the list stays out", settingPath(at)))
					return dropped{}, true
				}
				out = append(out, c)
			}
			return out, false
		case string:
			if !isPlaceholder(t) {
				return t, false
			}
			key := pathKey(at)
			if value, ok := now[key]; ok {
				placed[key] = true
				return value, false
			}
			*notes = append(*notes, fmt.Sprintf("setting %s held a secret that is not there now, so it stays out", settingPath(at)))
			return dropped{}, true
		}
		return v, false
	}
	out, _ := walk(kept, nil)
	if _, gone := out.(dropped); gone {
		out = nil
	}
	var ok bool
	for _, l := range leaves {
		if placed[pathKey(l.path)] {
			continue
		}
		if out, ok = setAt(out, l.path, l.value); !ok {
			return nil, false
		}
	}
	return out, true
}

func setAt(root any, path []any, value any) (any, bool) {
	if len(path) == 0 {
		return value, true
	}
	switch k := path[0].(type) {
	case string:
		if root == nil {
			root = map[string]any{}
		}
		obj, ok := root.(map[string]any)
		if !ok {
			return nil, false
		}
		child, ok := setAt(obj[k], path[1:], value)
		if !ok {
			return nil, false
		}
		obj[k] = child
		return obj, true
	case int:
		list, ok := root.([]any)
		if !ok || k >= len(list) {
			return nil, false
		}
		child, ok := setAt(list[k], path[1:], value)
		if !ok {
			return nil, false
		}
		list[k] = child
		return list, true
	}
	return nil, false
}

func settingPath(at []any) string {
	parts := make([]string, len(at))
	for i, p := range at {
		switch t := p.(type) {
		case string:
			parts[i] = t
		case int:
			parts[i] = strconv.Itoa(t)
		}
	}
	return strings.Join(parts, ".")
}

func decodeJSON(b json.RawMessage) (any, error) {
	if len(bytes.TrimSpace(b)) == 0 {
		return nil, nil
	}
	d := json.NewDecoder(bytes.NewReader(b))
	d.UseNumber()
	var v any
	if err := d.Decode(&v); err != nil {
		return nil, err
	}
	return v, nil
}

func canonicalJSON(b json.RawMessage) (json.RawMessage, error) {
	v, err := decodeJSON(b)
	if err != nil || v == nil {
		return nil, err
	}
	return json.Marshal(v)
}

func encodeSettings(v any) (json.RawMessage, error) {
	if v == nil {
		return nil, nil
	}
	return json.Marshal(v)
}
