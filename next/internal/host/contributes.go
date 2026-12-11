package host

import (
	"bytes"
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/stdotwork/pluxy/next/bounded"
	"github.com/stdotwork/pluxy/next/internal/commands"
	"github.com/stdotwork/pluxy/next/internal/hooks"
	"github.com/stdotwork/pluxy/next/internal/private"
	"github.com/stdotwork/pluxy/next/internal/routers"
	"github.com/stdotwork/pluxy/next/internal/rules"
	"github.com/stdotwork/pluxy/next/internal/uipiece"
	"github.com/stdotwork/pluxy/next/protocol"
)

const ManifestVersion = 2

const (
	KindProvider     = "provider"
	KindClient       = "client"
	KindTheme        = "theme"
	KindRules        = "rules"
	KindHook         = "hook"
	KindStrategy     = "strategy"
	KindVirtualModel = "virtual_model"
	KindListener     = "listener"
	KindCommand      = "command"
	KindPiece        = "piece"
	KindQuotaReader  = "quota_reader"
)

var residentKinds = []string{KindHook, KindStrategy, KindVirtualModel, KindListener}

const (
	MaxThemes      = 32
	MaxThemeBytes  = 256 << 10
	maxThemeName   = 64
	maxTitle       = 80
	maxSummary     = 300
	maxPermissions = 32
)

var Permissions = []string{protocol.PermAccountsRead, protocol.PermQuotaRead, protocol.PermUsageRead, protocol.PermNotify, protocol.PermGenerate, protocol.PermRoutingWrite}

type Requirements struct {
	Core string `json:"core,omitempty"`
}

type Contributions struct {
	Themes        []string        `json:"themes,omitempty"`
	Rules         []rules.Decl    `json:"rules,omitempty"`
	Hooks         []hooks.Decl    `json:"hooks,omitempty"`
	Events        []string        `json:"events,omitempty"`
	Routing       routers.Decls   `json:"routing,omitempty"`
	RulesBudgetMS *int            `json:"rules_budget_ms,omitempty"`
	Pieces        []uipiece.Decl  `json:"pieces,omitempty"`
	PiecesVersion *int            `json:"pieces_version,omitempty"`
	Commands      []commands.Decl `json:"commands,omitempty"`
}

var contributionKinds = map[string]string{"themes": KindTheme, "rules": KindRules, "hooks": KindHook, "events": KindListener, "routing": KindStrategy, "pieces": KindPiece, "commands": KindCommand}

var contributionSettings = []string{"rules_budget_ms", "pieces_version"}

type Theme struct {
	Name  string
	Title string
	Raw   []byte
}

var coreVersionPattern = regexp.MustCompile(`^v?(0|[1-9][0-9]{0,8})\.(0|[1-9][0-9]{0,8})\.(0|[1-9][0-9]{0,8})$`)

func (m *Manifest) Requirements() Requirements { return m.requires }

func (m *Manifest) Contributions() Contributions { return m.contributes }

func (m *Manifest) validateV2() error {
	for name, f := range map[string]struct {
		value string
		max   int
	}{"title": {m.Title, maxTitle}, "summary": {m.Summary, maxSummary}} {
		if f.value == "" || utf8.RuneCountInString(f.value) > f.max || strings.ContainsFunc(f.value, unicode.IsControl) {
			return fmt.Errorf("%s must be one line of 1 to %d characters", name, f.max)
		}
	}
	if err := strictObject("requires", m.Requires, &m.requires, []string{"core"}, func(key string) string {
		return fmt.Sprintf("requires.%s: this core cannot check this requirement (it checks: core)", key)
	}); err != nil {
		return err
	}
	if v := m.requires.Core; v != "" && !coreVersionPattern.MatchString(v) {
		return fmt.Errorf("requires.core %q is not a version of the form 1.2.3", v)
	}
	if len(m.Permissions) > maxPermissions {
		return fmt.Errorf("permissions lists more than %d permissions", maxPermissions)
	}
	for i, p := range m.Permissions {
		if !slices.Contains(Permissions, p) {
			return fmt.Errorf("permissions[%d]: %q is not a permission (%s)", i, p, strings.Join(Permissions, ", "))
		}
		if slices.Index(m.Permissions, p) != i {
			return fmt.Errorf("permissions: %q is listed twice", p)
		}
	}
	known := slices.Sorted(maps.Keys(contributionKinds))
	if err := strictObject("contributes", m.Contributes, &m.contributes, slices.Concat(known, contributionSettings), func(key string) string {
		return fmt.Sprintf("contributes.%s: this core does not know this kind of contribution (it reads: %s)", key, strings.Join(known, ", "))
	}); err != nil {
		return err
	}
	if err := m.contributes.validate(); err != nil {
		return err
	}
	if len(m.contributes.Hooks) > 0 && (len(m.Programs) == 0 || len(m.Protocol) == 0) {
		return errors.New("contributes.hooks needs a program to run the hooks: declare programs and protocol")
	}
	if !m.contributes.Routing.Empty() && (len(m.Programs) == 0 || len(m.Protocol) == 0) {
		return errors.New("contributes.routing needs a program to make the routing decisions: declare programs and protocol")
	}
	if len(m.contributes.Events) > 0 && (len(m.Programs) == 0 || len(m.Protocol) == 0) {
		return errors.New("contributes.events needs a program to send the events to: declare programs and protocol")
	}
	if len(m.contributes.Commands) > 0 && (len(m.Programs) == 0 || len(m.Protocol) == 0) {
		return errors.New("contributes.commands needs a program to run the commands: declare programs and protocol")
	}
	if err := checkEvents(m.contributes.Events, m.Permissions); err != nil {
		return err
	}
	if err := uipiece.Check(m.contributes.Pieces, m.contributes.PiecesVersion, uipiece.Package{Runs: m.Runs(),
		HasRules: len(m.contributes.Rules) > 0, HasHooks: len(m.contributes.Hooks) > 0}); err != nil {
		return err
	}
	if m.Runs() {
		return nil
	}
	if len(m.contributes.Themes) == 0 && len(m.contributes.Rules) == 0 && len(m.contributes.Pieces) == 0 {
		return errors.New("a package with no programs must contribute something: contributes lists nothing")
	}
	if m.UI != nil || m.Config != nil {
		return errors.New("ui and config need a program: declare programs and protocol, or leave them out")
	}
	return nil
}

func strictObject(field string, raw json.RawMessage, out any, known []string, unknown func(key string) string) error {
	if len(raw) == 0 || string(raw) == "null" {
		return nil
	}
	var keys map[string]json.RawMessage
	if err := json.Unmarshal(raw, &keys); err != nil {
		return fmt.Errorf("%s must be a JSON object: %w", field, err)
	}
	for _, k := range slices.Sorted(maps.Keys(keys)) {
		if !slices.Contains(known, k) {
			return errors.New(unknown(k))
		}
	}
	if err := json.Unmarshal(raw, out); err != nil {
		return fmt.Errorf("%s: %w", field, err)
	}
	return nil
}

func (c Contributions) validate() error {
	if len(c.Themes) > MaxThemes {
		return fmt.Errorf("contributes.themes lists more than %d patterns", MaxThemes)
	}
	for i, p := range c.Themes {
		if _, err := path.Match(p, ""); err != nil || p == "" || strings.Contains(p, `\`) || !filepath.IsLocal(filepath.FromSlash(p)) {
			return fmt.Errorf("contributes.themes[%d] %q is not a file pattern inside the package folder", i, p)
		}
	}
	if c.RulesBudgetMS != nil && len(c.Rules) == 0 {
		return errors.New("contributes.rules_budget_ms is the budget of the package's rules, and it has none")
	}
	if err := rules.Check(c.Rules, c.RulesBudgetMS); err != nil {
		return err
	}
	if err := hooks.Check(c.Hooks); err != nil {
		return err
	}
	if err := routers.Check(c.Routing); err != nil {
		return err
	}
	return commands.Check(c.Commands)
}

func checkEvents(types, permissions []string) error {
	if len(types) > protocol.MaxListenedEvents {
		return fmt.Errorf("contributes.events lists more than %d event types", protocol.MaxListenedEvents)
	}
	for i, t := range types {
		need, ok := protocol.EventPermission(t)
		switch {
		case !ok:
			return fmt.Errorf("contributes.events[%d]: %q is not an event type a package can listen to (core's are %s, a package's are ext.<publisher>/<name>.<event>)", i, t, strings.Join(protocol.EventTypes(), ", "))
		case slices.Index(types, t) != i:
			return fmt.Errorf("contributes.events: %q is listed twice", t)
		case need != "" && !slices.Contains(permissions, need):
			return fmt.Errorf("contributes.events[%d]: listening to %s needs the permission %s: add it to permissions", i, t, need)
		}
	}
	return nil
}

func (m *Manifest) Listens() []string { return m.contributes.Events }

func (m *Manifest) Allows(permission string) bool {
	return m.ManifestVersion >= 2 && slices.Contains(m.Permissions, permission)
}

func (m *Manifest) RuleSet() (*rules.Set, error) {
	if len(m.contributes.Rules) == 0 {
		return nil, nil
	}
	return rules.Compile(m.ID, m.Title, m.contributes.Rules, m.contributes.RulesBudgetMS)
}

func (m *Manifest) Kinds() []string {
	if m.app != nil {
		return []string{KindClient}
	}
	var kinds []string
	if m.Runs() && len(m.contributes.Hooks) == 0 && len(m.contributes.Events) == 0 && m.contributes.Routing.Empty() && !m.programPieces() && len(m.contributes.Commands) == 0 {
		kind := KindProvider
		if m.ManifestVersion < 2 {
			kind = cmp.Or(m.Kind, KindProvider)
		}
		kinds = append(kinds, kind)
	}
	if len(m.contributes.Hooks) > 0 {
		kinds = append(kinds, KindHook)
	}
	if len(m.contributes.Routing.Strategies) > 0 {
		kinds = append(kinds, KindStrategy)
	}
	if len(m.contributes.Routing.Models) > 0 {
		kinds = append(kinds, KindVirtualModel)
	}
	if len(m.contributes.Events) > 0 {
		kinds = append(kinds, KindListener)
	}
	if len(m.contributes.Commands) > 0 {
		kinds = append(kinds, KindCommand)
	}
	if len(m.contributes.Themes) > 0 {
		kinds = append(kinds, KindTheme)
	}
	if len(m.contributes.Rules) > 0 {
		kinds = append(kinds, KindRules)
	}
	if len(m.contributes.Pieces) > 0 {
		kinds = append(kinds, KindPiece)
	}
	return kinds
}

func KindsServed(kinds []string, info protocol.Info) []string {
	served := KindProvider
	switch {
	case slices.Contains(info.Operations, protocol.OpGenerate):
	case ReportsQuota(info):
		served = KindQuotaReader
	default:
		return slices.Clone(kinds)
	}
	rest := slices.DeleteFunc(slices.Clone(kinds), func(k string) bool { return k == KindProvider || k == KindQuotaReader })
	return append([]string{served}, rest...)
}

func (m *Manifest) programPieces() bool {
	return slices.ContainsFunc(m.contributes.Pieces, func(d uipiece.Decl) bool { return d.From() == uipiece.SourceProgram })
}

func (m *Manifest) Resident() bool {
	return m.ManifestVersion >= 2 && resident(m.Kinds())
}

func resident(kinds []string) bool {
	return slices.ContainsFunc(kinds, func(kind string) bool { return slices.Contains(residentKinds, kind) })
}

func (m *Manifest) ContributionCounts() (map[string]int, error) {
	counts := map[string]int{}
	files, err := m.ThemeFiles()
	if err != nil {
		return nil, err
	}
	if len(files) > 0 {
		counts[KindTheme] = len(files)
	}
	if n := len(m.contributes.Rules); n > 0 {
		counts[KindRules] = n
	}
	if n := len(m.contributes.Hooks); n > 0 {
		counts[KindHook] = n
	}
	if n := len(m.contributes.Routing.Strategies); n > 0 {
		counts[KindStrategy] = n
	}
	if n := len(m.contributes.Routing.Models); n > 0 {
		counts[KindVirtualModel] = n
	}
	if n := len(m.contributes.Events); n > 0 {
		counts[KindListener] = n
	}
	if n := len(m.contributes.Pieces); n > 0 {
		counts[KindPiece] = n
	}
	if n := len(m.contributes.Commands); n > 0 {
		counts[KindCommand] = n
	}
	return counts, nil
}

func (m *Manifest) ThemeFiles() ([]string, error) {
	if len(m.contributes.Themes) == 0 {
		return nil, nil
	}
	matched := make([]bool, len(m.contributes.Themes))
	var files []string
	err := filepath.WalkDir(m.dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			return nil
		}
		rel, err := filepath.Rel(m.dir, p)
		if err != nil {
			return err
		}
		rel = filepath.ToSlash(rel)
		hit := false
		for i, pattern := range m.contributes.Themes {
			if ok, _ := path.Match(pattern, rel); ok {
				matched[i], hit = true, true
			}
		}
		if !hit {
			return nil
		}
		if !d.Type().IsRegular() {
			return fmt.Errorf("theme %s is not a regular file", rel)
		}
		files = append(files, rel)
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("extension %s: %w", m.ID, err)
	}
	for i, ok := range matched {
		if !ok {
			return nil, fmt.Errorf("extension %s: contributes.themes[%d] %q matches no file", m.ID, i, m.contributes.Themes[i])
		}
	}
	if len(files) > MaxThemes {
		return nil, fmt.Errorf("extension %s: contributes.themes matches %d files, more than %d", m.ID, len(files), MaxThemes)
	}
	return files, nil
}

func (m *Manifest) Themes() (files []string, themes []Theme, err error) {
	if files, err = m.ThemeFiles(); err != nil {
		return nil, nil, err
	}
	if themes, err = m.readThemes(files); err != nil {
		return nil, nil, err
	}
	return files, themes, nil
}

func (m *Manifest) readThemes(files []string) ([]Theme, error) {
	themes := make([]Theme, 0, len(files))
	for _, rel := range files {
		name, ok := strings.CutSuffix(path.Base(rel), ".json")
		if !ok || !ValidThemeName(name) {
			return nil, fmt.Errorf("extension %s: theme %s: the file name must be 1 to %d characters from a-z, 0-9 and - followed by .json", m.ID, rel, maxThemeName)
		}
		if slices.ContainsFunc(themes, func(t Theme) bool { return t.Name == name }) {
			return nil, fmt.Errorf("extension %s: two theme files are named %s.json", m.ID, name)
		}
		raw, err := readLimited(filepath.Join(m.dir, filepath.FromSlash(rel)), MaxThemeBytes)
		if err != nil {
			return nil, fmt.Errorf("extension %s: theme %s: %w", m.ID, rel, err)
		}
		title, ok := ParseTheme(raw)
		if !ok {
			return nil, fmt.Errorf("extension %s: theme %s must be one valid UTF-8 JSON object", m.ID, rel)
		}
		themes = append(themes, Theme{Name: name, Title: title, Raw: raw})
	}
	return themes, nil
}

func readLimited(name string, limit int64) ([]byte, error) {
	f, err := private.Open(name)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	b, err := bounded.ReadAll(f, limit)
	if errors.Is(err, bounded.ErrTooLarge) {
		return nil, fmt.Errorf("larger than %d KiB", limit>>10)
	}
	if err != nil {
		return nil, err
	}
	return b, nil
}

func ValidThemeName(s string) bool {
	if len(s) == 0 || len(s) > maxThemeName {
		return false
	}
	for i := range len(s) {
		c := s[i]
		if !((c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') || c == '-') {
			return false
		}
	}
	return true
}

func ParseTheme(b []byte) (name string, ok bool) {
	if !utf8.Valid(b) {
		return "", false
	}
	dec := json.NewDecoder(bytes.NewReader(b))
	var obj map[string]json.RawMessage
	if err := dec.Decode(&obj); err != nil || obj == nil {
		return "", false
	}
	if err := dec.Decode(new(any)); err != io.EOF {
		return "", false
	}
	if raw, has := obj["name"]; has {
		var s string
		if json.Unmarshal(raw, &s) == nil {
			name = s
		}
	}
	return name, true
}

func CoreSatisfies(core, required string) bool {
	if required == "" {
		return true
	}
	have, ok := parseCoreVersion(core)
	if !ok {
		return true
	}
	want, _ := parseCoreVersion(required)
	return slices.Compare(have, want) >= 0
}

func parseCoreVersion(v string) ([]int, bool) {
	m := coreVersionPattern.FindStringSubmatch(v)
	if m == nil {
		return nil, false
	}
	out := make([]int, 3)
	for i := range out {
		out[i], _ = strconv.Atoi(m[i+1])
	}
	return out, true
}

func ValidCoreVersion(v string) bool { return coreVersionPattern.MatchString(v) }
