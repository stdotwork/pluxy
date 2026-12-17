package core

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"reflect"
	"slices"
	"strings"
	"sync"
	"unicode/utf8"

	"github.com/stdotwork/pluxy/next/internal/configdoc"
	"github.com/stdotwork/pluxy/next/internal/extconfig"
	"github.com/stdotwork/pluxy/next/internal/legacy"
	"github.com/stdotwork/pluxy/next/internal/private"
	"github.com/stdotwork/pluxy/next/internal/server"
)

type movedValue struct {
	from, to string
	per      float64
}

type movedSetting struct {
	path     []string
	pkg      string
	what     string
	on       string
	values   []movedValue
	gathered string
	gather   []string
	fresh    extconfig.Values
}

var settingsMovedToPackages = []movedSetting{{
	path: []string{"routing", "ignition"},
	pkg:  "pluxy/cache-keeper",
	what: "window ignition",
	on:   "enabled",
	values: []movedValue{
		{from: "enabled", to: "start_windows"},
		{from: "start_hour", to: "start_hour"},
		{from: "end_hour", to: "end_hour"},
		{from: "end_grace_ms", to: "end_grace_minutes", per: 60000},
		{from: "grace_ms", to: "grace_seconds", per: 1000},
		{from: "retry_ms", to: "retry_minutes", per: 60000},
		{from: "backoff_multiplier", to: "backoff_multiplier"},
		{from: "max_failures", to: "max_failures"},
		{from: "hold_ms", to: "hold_seconds", per: 1000},
	},
	gathered: "window_choices",
	gather:   []string{"extensions", "accounts"},
	fresh:    extconfig.Values{"keep_chats_warm": json.RawMessage("false")},
}}

func (m movedSetting) key() string { return strings.Join(m.path, ".") }

func (m movedSetting) marker() string { return m.values[0].to }

func (m movedSetting) settingNames() []string {
	names := make([]string, 0, len(m.values)+1)
	for _, v := range m.values {
		names = append(names, v.to)
	}
	return append(names, m.gathered)
}

func (m movedSetting) refusal() string {
	return fmt.Sprintf("%s moved out of core into package %s: set it with that package's settings (%s), through PATCH /extensions/%s/config or the package's settings in the panel",
		m.key(), m.pkg, strings.Join(m.settingNames(), ", "), m.pkg)
}

func (m movedSetting) mapped(old map[string]json.RawMessage) (extconfig.Values, error) {
	out := extconfig.Values{}
	for _, v := range m.values {
		raw, ok := old[v.from]
		if !ok || isJSONNull(raw) {
			continue
		}
		if v.per == 0 {
			out[v.to] = raw
			continue
		}
		var n float64
		if err := json.Unmarshal(raw, &n); err != nil {
			return nil, fmt.Errorf("%s.%s is not a number", m.key(), v.from)
		}
		b, err := json.Marshal(n / v.per)
		if err != nil {
			return nil, fmt.Errorf("%s.%s: %w", m.key(), v.from, err)
		}
		out[v.to] = b
	}
	gathered := map[string]json.RawMessage{}
	for _, k := range m.gather {
		if raw, ok := old[k]; ok && !isJSONNull(raw) {
			gathered[k] = raw
		}
	}
	text, err := json.Marshal(gathered)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", m.key(), err)
	}
	if out[m.gathered], err = json.Marshal(string(text)); err != nil {
		return nil, fmt.Errorf("%s: %w", m.key(), err)
	}
	return out, nil
}

func (m movedSetting) gatheredLength(values extconfig.Values) int {
	var s string
	if json.Unmarshal(values[m.gathered], &s) != nil {
		return 0
	}
	return utf8.RuneCountInString(s)
}

func isJSONNull(raw json.RawMessage) bool {
	return string(bytes.TrimSpace(raw)) == "null"
}

func movedIn(body []byte) (movedSetting, bool) {
	for _, m := range settingsMovedToPackages {
		if namesPath(body, m.path) {
			return m, true
		}
	}
	return movedSetting{}, false
}

func namesPath(body []byte, path []string) bool {
	raw := json.RawMessage(body)
	for _, k := range path {
		var obj map[string]json.RawMessage
		if json.Unmarshal(raw, &obj) != nil {
			return false
		}
		if raw = obj[k]; raw == nil {
			return false
		}
	}
	return true
}

func valueAt(doc []byte, path []string) (json.RawMessage, bool) {
	raw := json.RawMessage(doc)
	for _, k := range path {
		var obj map[string]json.RawMessage
		if json.Unmarshal(raw, &obj) != nil {
			return nil, false
		}
		v, ok := obj[k]
		if !ok || isJSONNull(v) {
			return nil, false
		}
		raw = v
	}
	return raw, true
}

type movedState struct {
	poke    chan struct{}
	running sync.WaitGroup
	moving  sync.Mutex
	mu      sync.Mutex
	logged  map[string]string
}

var errMoveWaits = errors.New("the move waits")

func (c *Core) startMovedSettings() {
	c.moved.running.Go(func() {
		for {
			select {
			case <-c.bgCtx.Done():
				return
			case <-c.moved.poke:
				c.moveSettings(c.bgCtx)
			}
		}
	})
	c.pokeMovedSettings()
}

func (c *Core) yamlMovedSettingsTarget(id string) bool {
	return c.isYAML() && slices.ContainsFunc(settingsMovedToPackages, func(m movedSetting) bool { return m.pkg == id })
}

func (c *Core) pokeMovedSettings() {
	select {
	case c.moved.poke <- struct{}{}:
	default:
	}
}

func (c *Core) moveSettings(ctx context.Context) {
	if c.opts.SafeMode {
		return
	}
	c.moved.moving.Lock()
	defer c.moved.moving.Unlock()
	c.moveSettingsHeld(ctx)
}

func (c *Core) moveSettingsHeld(ctx context.Context) {
	b, err := private.ReadFile(c.opts.ConfigPath)
	if err != nil {
		return
	}
	isYAML := c.isYAML()
	doc := b
	if isYAML {
		res, err := legacy.Translate(b)
		if err != nil {
			return
		}
		if doc, err = json.Marshal(res.Config); err != nil {
			return
		}
	}
	sum := sha256.Sum256(b)
	for _, m := range settingsMovedToPackages {
		raw, ok := valueAt(doc, m.path)
		if !ok || ctx.Err() != nil {
			continue
		}
		err := c.moveSetting(ctx, m, raw, isYAML, string(sum[:]))
		if err != nil && !errors.Is(err, errMoveWaits) && ctx.Err() == nil {
			log.Printf("error: config: %s: %v", m.key(), err)
		}
	}
}

func (c *Core) logMoveOnce(m movedSetting, hash, format string, args ...any) {
	c.moved.mu.Lock()
	defer c.moved.mu.Unlock()
	if c.moved.logged[m.key()] == hash {
		return
	}
	if c.moved.logged == nil {
		c.moved.logged = map[string]string{}
	}
	c.moved.logged[m.key()] = hash
	log.Printf(format, args...)
}

func (c *Core) moveSetting(ctx context.Context, m movedSetting, raw json.RawMessage, isYAML bool, hash string) error {
	var old map[string]json.RawMessage
	if err := json.Unmarshal(raw, &old); err != nil {
		return errors.New("it is not an object, so it is left as it is")
	}
	if !bytes.Equal(bytes.TrimSpace(old[m.on]), []byte("true")) {
		if isYAML {
			return c.keepMovedOff(m)
		}
		if err := c.dropMovedSetting(m, raw, func() error { return c.keepMovedOff(m) }); err != nil {
			return err
		}
		log.Printf("config: %s was off, so it is removed from the config; %s now comes in package %s", m.key(), m.what, m.pkg)
		return nil
	}
	stored, err := c.settings.Load(m.pkg)
	if err != nil {
		return err
	}
	if _, set := stored.Values[m.marker()]; set {
		if isYAML {
			c.logMoveOnce(m, hash, "config: %s is not read: %s is set in the settings of package %s", m.key(), m.what, m.pkg)
			return nil
		}
		if err := c.dropMovedSetting(m, raw, nil); err != nil {
			return err
		}
		log.Printf("config: %s is removed from the config: package %s already has its own %s settings, which stay as they are", m.key(), m.pkg, m.what)
		return nil
	}
	values, err := m.mapped(old)
	if err != nil {
		return err
	}
	if n := m.gatheredLength(values); n > extconfig.MaxString {
		c.logMoveOnce(m, hash, "config: %s is kept and not moved: its %s are %d characters as %s, and package %s takes at most %d; shorten them, or set the settings of package %s by hand and remove %s",
			m.key(), strings.Join(m.gather, " and "), n, m.gathered, m.pkg, extconfig.MaxString, m.pkg, m.key())
		return errMoveWaits
	}
	started, err := c.readyMovedPackage(ctx, m, hash)
	if err != nil {
		return err
	}
	if started {
		if _, err := c.changeSettingsWith(m.pkg, func(now extconfig.Values) extconfig.Values {
			fresh := extconfig.Values{}
			for k, v := range m.fresh {
				if _, set := now[k]; !set {
					fresh[k] = v
				}
			}
			return fresh
		}); err != nil {
			if _, offErr := c.setEnabledFromCore(m.pkg, false); offErr != nil {
				return fmt.Errorf("writing the settings of package %s: %w; turning it off again: %v; %s stays in the config", m.pkg, err, offErr, m.key())
			}
			return fmt.Errorf("writing the settings of package %s: %w; it is turned off again, and %s stays in the config", m.pkg, err, m.key())
		}
	}
	if isYAML {
		_, merged, err := c.mergeMovedSettings(m, stored.Values, values)
		if err != nil {
			return fmt.Errorf("writing the settings of package %s: %w; %s stays in the config", m.pkg, err, m.key())
		}
		if !merged {
			c.logMoveOnce(m, hash, "config: %s is not read: %s is set in the settings of package %s", m.key(), m.what, m.pkg)
			return nil
		}
		log.Printf("config: %s is moved into the settings of package %s, which now runs %s; the config file is left as it is and core reads %s from the package's settings", m.key(), m.pkg, m.what, m.what)
		return nil
	}
	merged := false
	var w movedWrite
	if err := c.dropMovedSetting(m, raw, func() error {
		var err error
		if w, merged, err = c.mergeMovedSettings(m, stored.Values, values); err != nil {
			return fmt.Errorf("writing the settings of package %s: %w; %s stays in the config", m.pkg, err, m.key())
		}
		return nil
	}); err != nil {
		if merged {
			if undoErr := c.undoMovedSettings(m, w); undoErr != nil {
				return fmt.Errorf("%w; putting back the settings of package %s: %v", err, m.pkg, undoErr)
			}
			log.Printf("config: %s stays in the config, so the settings written for it in package %s are put back; the next load moves it again", m.key(), m.pkg)
		}
		return err
	}
	if !merged {
		log.Printf("config: %s is removed from the config: package %s got its own %s settings while it was being moved, which stay as they are", m.key(), m.pkg, m.what)
		return nil
	}
	log.Printf("config: %s is moved into the settings of package %s, which now runs %s, and removed from the config", m.key(), m.pkg, m.what)
	return nil
}

var errMovedValueChanged = errors.New("the setting changed while it was being moved")

func sameMovedValue(doc []byte, path []string, read json.RawMessage) bool {
	now, ok := valueAt(doc, path)
	if !ok {
		return false
	}
	var a, b any
	return json.Unmarshal(now, &a) == nil && json.Unmarshal(read, &b) == nil && reflect.DeepEqual(a, b)
}

type movedWrite struct {
	wrote, before extconfig.Values
}

func (c *Core) mergeMovedSettings(m movedSetting, read, values extconfig.Values) (movedWrite, bool, error) {
	var w movedWrite
	merged, err := c.changeSettingsWith(m.pkg, func(now extconfig.Values) extconfig.Values {
		if _, set := now[m.marker()]; set {
			return nil
		}
		change, before := extconfig.Values{}, extconfig.Values{}
		for k, v := range values {
			if bytes.Equal(now[k], read[k]) {
				change[k] = v
				before[k] = now[k]
			}
		}
		w = movedWrite{wrote: change, before: before}
		return change
	})
	return w, merged, err
}

func (c *Core) undoMovedSettings(m movedSetting, w movedWrite) error {
	_, err := c.changeSettingsWith(m.pkg, func(now extconfig.Values) extconfig.Values {
		undo := extconfig.Values{}
		for k, v := range w.wrote {
			if !bytes.Equal(now[k], v) {
				continue
			}
			if prev := w.before[k]; prev != nil {
				undo[k] = prev
			} else {
				undo[k] = json.RawMessage("null")
			}
		}
		if len(undo) == 0 {
			return nil
		}
		return undo
	})
	return err
}

func (c *Core) keepMovedOff(m movedSetting) error {
	if _, installed := c.cur.Load().pkgs[m.pkg]; !installed {
		return nil
	}
	wrote, err := c.changeSettingsWith(m.pkg, func(now extconfig.Values) extconfig.Values {
		if _, set := now[m.marker()]; set {
			return nil
		}
		return extconfig.Values{m.marker(): json.RawMessage("false")}
	})
	if err != nil {
		return fmt.Errorf("writing the settings of package %s: %w; %s stays in the config", m.pkg, err, m.key())
	}
	if !wrote {
		return nil
	}
	log.Printf("config: %s was off, so %s stays off in package %s (%s false)", m.key(), m.what, m.pkg, m.marker())
	return nil
}

func (c *Core) readyMovedPackage(ctx context.Context, m movedSetting, hash string) (started bool, err error) {
	p, installed := c.cur.Load().pkgs[m.pkg]
	if installed && p.Enabled {
		return false, nil
	}
	if home := c.homeOfPackage(m.pkg); home != "" {
		c.logMoveOnce(m, hash, "config: %s is kept but not read: %s now comes in package %s, which is managed on your home %s while this pluxy is linked to it; once the home has it turned on, this device does too and core moves the setting into it",
			m.key(), m.what, m.pkg, home)
		return false, errMoveWaits
	}
	switch {
	case installed:
		if _, err := c.SetEnabled(m.pkg, true); err != nil {
			return false, fmt.Errorf("turning on package %s: %w; %s stays in the config", m.pkg, err, m.key())
		}
		log.Printf("config: turned on package %s to run %s", m.pkg, m.what)
		return true, nil
	case c.opts.Bundled == "":
		c.logMoveOnce(m, hash, "config: %s is kept but not read: %s now comes in package %s, which this pluxy does not bundle; install it with pluxy ext install %s, and core moves the setting into it",
			m.key(), m.what, m.pkg, m.pkg)
		return false, errMoveWaits
	}
	if _, err := c.installPackage(ctx, InstallRequest{ID: m.pkg, Registry: server.BundledRegistry, Enable: true}, true); err != nil {
		return false, fmt.Errorf("installing package %s from the bundled registry: %w; %s stays in the config until the package is installed (pluxy ext install %s)", m.pkg, err, m.key(), m.pkg)
	}
	log.Printf("config: installed package %s from the bundled registry to run %s", m.pkg, m.what)
	return true, nil
}

func (c *Core) dropMovedSetting(m movedSetting, read json.RawMessage, first func() error) error {
	err := c.WriteConfig("moving "+m.key()+" into package "+m.pkg, func(cur []byte) ([]byte, error) {
		if !sameMovedValue(cur, m.path, read) {
			return nil, errMovedValueChanged
		}
		if first != nil {
			if err := first(); err != nil {
				return nil, err
			}
		}
		return c.edit(func(d *configdoc.Doc) error {
			d.Delete(m.path...)
			return nil
		})(cur)
	})
	if errors.Is(err, errMovedValueChanged) {
		log.Printf("config: %s changed while it was being moved into package %s, so it stays in the config; the next load moves it as it is now", m.key(), m.pkg)
		return errMoveWaits
	}
	return err
}
