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

	"github.com/stdotwork/pluxy/next/internal/cred"
	"github.com/stdotwork/pluxy/next/internal/proxyurl"
	"github.com/stdotwork/pluxy/next/internal/route"
	"github.com/stdotwork/pluxy/next/internal/upheader"
	"github.com/stdotwork/pluxy/next/protocol"
)

type AccountSettings struct {
	Account        string             `json:"account"`
	Extension      string             `json:"extension"`
	Added          time.Time          `json:"added"`
	Label          string             `json:"label,omitempty"`
	Disabled       bool               `json:"disabled,omitempty"`
	Priority       int                `json:"priority,omitempty"`
	Weight         *int               `json:"weight,omitempty"`
	QuotaOnly      bool               `json:"quota_only,omitempty"`
	SpendPaidUsage bool               `json:"spend_paid_usage,omitempty"`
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

var ErrAccountGone = errors.New("the account is gone")

func (m *Management) AccountSettings(r cred.Record) (AccountSettings, error) {
	a := r.Account
	s := AccountSettings{Account: r.ID, Extension: r.Extension, Added: r.CreatedAt.UTC(), Disabled: r.Disabled,
		Priority: a.Priority, Weight: a.Weight, QuotaOnly: a.QuotaOnly, SpendPaidUsage: a.SpendPaidUsage,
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

func (m *Management) RestoreAccountSettings(kept AccountSettings, check func(now AccountSettings) error) (before, after cred.Record, notes []string, err error) {
	id := kept.Account
	if _, ok := configured(m.cfg(), id); ok {
		return before, after, nil, fmt.Errorf("%w: account %q is set in the config file now, so its settings go back with a config revision", ErrAccountGone, id)
	}
	cur, ok := m.creds.Record(id)
	if !ok || !cur.CreatedAt.Equal(kept.Added) {
		return before, after, nil, fmt.Errorf("%w: account %q was removed after this revision was kept, so nothing was put back", ErrAccountGone, id)
	}
	label, disabled := kept.Label, kept.Disabled
	if cur.Home != "" {
		if check != nil {
			if err := m.checkSettings(cur, check); err != nil {
				return before, after, nil, err
			}
		}
		after, err = m.creds.SetAccountWith(id, nil, &disabled, nil)
		if err != nil {
			return cur, after, nil, err
		}
		return cur, after, []string{"it is lent by its home, which keeps its other settings, so only whether it is turned off went back"}, nil
	}
	before = cur
	change := func(a *route.Account, rec cred.Record) error {
		before, notes = rec, nil
		if !rec.CreatedAt.Equal(kept.Added) {
			return fmt.Errorf("%w: account %q was removed after this revision was kept, so nothing was put back", ErrAccountGone, id)
		}
		if check != nil {
			if err := m.checkSettings(rec, check); err != nil {
				return err
			}
		}
		was := cloneAccount(*a)
		notes = m.restoreAccount(a, kept)
		return m.movedSecrets(was, *a, &rec.Credential, storedAccount, map[string]json.RawMessage{})
	}
	after, err = m.creds.SetAccountWith(id, change, &disabled, &label)
	if errors.Is(err, cred.ErrNotFound) {
		err = fmt.Errorf("%w: account %q was removed after this revision was kept, so nothing was put back", ErrAccountGone, id)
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
	a.Headers, headerNotes = restoredHeaders(kept.Headers, a.Headers)
	notes = append(notes, headerNotes...)
	var settingNotes []string
	a.Settings, settingNotes = m.restoredSettings(kept.Settings, a.Settings)
	return append(notes, settingNotes...)
}

func restoredHeaders(kept, cur map[string]string) (map[string]string, []string) {
	var out map[string]string
	put := func(k, v string) {
		if out == nil {
			out = map[string]string{}
		}
		out[k] = v
	}
	var notes []string
	for _, k := range slices.Sorted(maps.Keys(kept)) {
		if !upheader.Secret(k) {
			put(k, kept[k])
		} else if _, ok := cur[k]; !ok {
			notes = append(notes, fmt.Sprintf("header %s held a secret that is not there now, so it stays out", k))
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
	var walk func(v any, at []any) (any, bool, bool)
	walk = func(v any, at []any) (any, bool, bool) {
		switch t := v.(type) {
		case map[string]any:
			out := map[string]any{}
			for _, k := range slices.Sorted(maps.Keys(t)) {
				c, keep, ok := walk(t[k], append(slices.Clone(at), k))
				if !ok {
					return nil, false, false
				}
				if keep {
					out[k] = c
				}
			}
			return out, true, true
		case []any:
			out := make([]any, 0, len(t))
			for i, c := range t {
				c, keep, ok := walk(c, append(slices.Clone(at), i))
				if !ok || !keep {
					return nil, false, false
				}
				out = append(out, c)
			}
			return out, true, true
		case string:
			if !isPlaceholder(t) {
				return t, true, true
			}
			key := pathKey(at)
			if value, ok := now[key]; ok {
				placed[key] = true
				return value, true, true
			}
			*notes = append(*notes, fmt.Sprintf("setting %s held a secret that is not there now, so it stays out", settingPath(at)))
			return nil, false, true
		}
		return v, true, true
	}
	out, keep, ok := walk(kept, nil)
	if !ok {
		return nil, false
	}
	if !keep {
		out = nil
	}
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
