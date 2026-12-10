package host

import (
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/stdotwork/pluxy/next/internal/testenv"
)

func themePackage(t *testing.T, edit func(m map[string]any), files map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	m := map[string]any{
		"manifest_version": 2, "id": "acme/themes", "version": "1.0.0",
		"title": "Acme themes", "summary": "Two themes.",
		"contributes": map[string]any{"themes": []string{"themes/*.json"}},
	}
	if edit != nil {
		edit(m)
	}
	b, err := json.Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, ManifestFile), b, 0o644); err != nil {
		t.Fatal(err)
	}
	for name, body := range files {
		p := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return filepath.Join(dir, ManifestFile)
}

var twoThemes = map[string]string{
	"themes/dusk.json":  `{"name": "Dusk", "tokens": {}}`,
	"themes/paper.json": `{"tokens": {}}`,
	"README.md":         "not a theme",
}

func TestThemeOnlyPackage(t *testing.T) {
	path := themePackage(t, func(m map[string]any) {
		m["requires"] = map[string]any{"core": "0.40.0"}
		m["permissions"] = []string{"notify"}
	}, twoThemes)
	c, err := ReadContents(path)
	if err != nil {
		t.Fatal(err)
	}
	m := c.Manifest
	if m.Runs() || !slices.Equal(m.Kinds(), []string{KindTheme}) || m.Title != "Acme themes" || m.Requirements().Core != "0.40.0" {
		t.Fatalf("manifest = %+v, kinds %v", m, m.Kinds())
	}
	if len(c.Themes) != 2 || c.Themes[0].Name != "dusk" || c.Themes[0].Title != "Dusk" || c.Themes[1].Name != "paper" || c.Themes[1].Title != "" {
		t.Fatalf("themes = %+v", c.Themes)
	}
	if counts, err := m.ContributionCounts(); err != nil || counts[KindTheme] != 2 {
		t.Fatalf("counts = %v, %v", counts, err)
	}

	if err := os.WriteFile(filepath.Join(filepath.Dir(path), "themes", "dusk.json"), []byte(`{"name": "Dawn", "tokens": {}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	changed, err := Fingerprint(path)
	if err != nil {
		t.Fatal(err)
	}
	if changed == c.Fingerprint {
		t.Fatal("changing a theme file left the fingerprint as it was")
	}
	if err := os.WriteFile(filepath.Join(filepath.Dir(path), "README.md"), []byte("changed"), 0o644); err != nil {
		t.Fatal(err)
	}
	if other, _ := Fingerprint(path); other != changed {
		t.Fatal("a file no theme pattern matches changed the fingerprint")
	}
}

func TestProviderPackageWithThemes(t *testing.T) {
	path := themePackage(t, func(m map[string]any) {
		m["protocol"] = []int{0}
		m["programs"] = map[string]string{runtime.GOOS + "/" + runtime.GOARCH: "prog"}
	}, map[string]string{"prog": "program", "themes/dusk.json": `{}`})
	c, err := ReadContents(path)
	if err != nil {
		t.Fatal(err)
	}
	if !c.Manifest.Runs() || !slices.Equal(c.Manifest.Kinds(), []string{KindProvider, KindTheme}) || len(c.Themes) != 1 {
		t.Fatalf("kinds %v, themes %+v", c.Manifest.Kinds(), c.Themes)
	}
}

func TestManifestVersion2Refusals(t *testing.T) {
	set := func(k string, v any) func(map[string]any) { return func(m map[string]any) { m[k] = v } }
	for name, tc := range map[string]struct {
		edit func(map[string]any)
		want string
	}{
		"version 3":                  {set("manifest_version", 3), "manifest_version 3 is not supported"},
		"no title":                   {set("title", ""), "title must be"},
		"summary on two lines":       {set("summary", "one\ntwo"), "summary must be"},
		"unknown contribution":       {set("contributes", map[string]any{"themes": []string{"themes/*.json"}, "theme": []string{"x"}}), "contributes.theme: this core does not know"},
		"kind this core lacks":       {set("contributes", map[string]any{"themes": []string{"themes/*.json"}, "widgets": []any{}}), "contributes.widgets: this core does not know this kind of contribution (it reads: commands, events, hooks, pieces, routing, rules, themes)"},
		"contributes not an object":  {set("contributes", []string{"themes"}), "contributes must be a JSON object"},
		"unknown requirement":        {set("requires", map[string]any{"core": "1.0.0", "protocol": []int{0}}), "requires.protocol: this core cannot check this requirement"},
		"core not a version":         {set("requires", map[string]any{"core": "latest"}), "requires.core \"latest\" is not a version"},
		"unknown permission":         {set("permissions", []string{"secrets.read"}), "\"secrets.read\" is not a permission"},
		"permission twice":           {set("permissions", []string{"notify", "notify"}), "\"notify\" is listed twice"},
		"nothing to run or show":     {set("contributes", map[string]any{}), "a package with no programs must contribute something"},
		"no contributes, no program": {func(m map[string]any) { delete(m, "contributes") }, "must contribute something"},
		"pattern leaves the folder":  {set("contributes", map[string]any{"themes": []string{"../*.json"}}), "not a file pattern inside the package folder"},
		"absolute pattern":           {set("contributes", map[string]any{"themes": []string{"/etc/*.json"}}), "not a file pattern inside the package folder"},
		"bad pattern":                {set("contributes", map[string]any{"themes": []string{"themes/[.json"}}), "not a file pattern"},
		"too many patterns":          {set("contributes", map[string]any{"themes": slices.Repeat([]string{"themes/*.json"}, MaxThemes+1)}), "more than 32 patterns"},
		"pages without a program":    {set("ui", map[string]any{"version": 0, "dir": "ui", "pages": []any{map[string]any{"id": "a", "title": "A", "short": "A", "path": "a.html"}}}), "ui and config need a program"},
		"protocol without programs":  {set("protocol", []int{0}), "has no program for"},
		"events with protocol only": {func(m map[string]any) {
			m["protocol"] = []int{0}
			m["contributes"] = map[string]any{"events": []string{"core.started"}}
		}, "contributes.events needs a program"},
		"unknown event":            {listens([]string{"quota.changed"}, nil), "\"quota.changed\" is not an event type a package can listen to"},
		"event twice":              {listens([]string{"core.started", "core.started"}, nil), "\"core.started\" is listed twice"},
		"event without permission": {listens([]string{"quota.updated"}, []string{"notify"}), "listening to quota.updated needs the permission quota.read"},
		"ext event without name":   {listens([]string{"ext.acme/other"}, nil), "is not an event type"},
		"too many events":          {listens(slices.Repeat([]string{"core.started"}, 33), nil), "more than 32 event types"},
		"hooks with protocol only": {func(m map[string]any) {
			m["protocol"] = []int{0}
			m["contributes"] = map[string]any{"hooks": []any{map[string]any{"id": "g", "phase": "request", "mode": "gate", "on_error": "pass"}}}
		}, "contributes.hooks needs a program to run the hooks"},
		"commands with protocol only": {func(m map[string]any) {
			m["protocol"] = []int{0}
			m["contributes"] = map[string]any{"commands": []any{map[string]any{"name": "go", "summary": "Goes."}}}
		}, "contributes.commands needs a program to run the commands"},
		"command with a bad name":       {commandsManifest(map[string]any{"name": "Go", "summary": "Goes."}), "contributes.commands[0] (Go): name must be"},
		"command with an unknown field": {commandsManifest(map[string]any{"name": "go", "summary": "Goes.", "args": 1}), "unknown field"},
		"two commands of one name":      {commandsManifest(map[string]any{"name": "go", "summary": "Goes."}, map[string]any{"name": "go", "summary": "Again."}), "the name \"go\" is used twice"},
		"too many commands":             {commandsManifest(slices.Repeat([]any{map[string]any{"name": "go", "summary": "Goes."}}, 33)...), "more than 32 commands"},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := ReadContents(themePackage(t, tc.edit, twoThemes))
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("error = %v, want one containing %q", err, tc.want)
			}
		})
	}
}

func piece(edit func(p map[string]any)) map[string]any {
	p := map[string]any{"slot": "home.card", "id": "today", "title": "Today", "shape": "stat"}
	if edit != nil {
		edit(p)
	}
	return p
}

func withPieces(runs bool, contributes map[string]any) func(map[string]any) {
	return func(m map[string]any) {
		if runs {
			m["protocol"] = []int{0}
			m["programs"] = map[string]string{runtime.GOOS + "/" + runtime.GOARCH: "prog"}
		}
		m["contributes"] = contributes
	}
}

func TestPiecesPackage(t *testing.T) {
	path := themePackage(t, withPieces(true, map[string]any{"pieces_version": 0, "pieces": []any{
		piece(nil),
		piece(func(p map[string]any) {
			p["id"], p["slot"], p["shape"], p["source"] = "quota", "account.detail", "meters", "quota.account"
		}),
	}}), map[string]string{"prog": "program"})
	c, err := ReadContents(path)
	if err != nil {
		t.Fatal(err)
	}
	m := c.Manifest
	if !slices.Equal(m.Kinds(), []string{KindPiece}) || m.Resident() || len(m.Contributions().Pieces) != 2 {
		t.Fatalf("kinds %v, resident %v, pieces %+v", m.Kinds(), m.Resident(), m.Contributions().Pieces)
	}
	if counts, err := m.ContributionCounts(); err != nil || counts[KindPiece] != 2 {
		t.Fatalf("counts = %v, %v", counts, err)
	}
}

func TestAProviderWhosePiecesComeFromCoreIsStillAProvider(t *testing.T) {
	path := themePackage(t, withPieces(true, map[string]any{"pieces": []any{
		piece(func(p map[string]any) {
			p["slot"], p["shape"], p["source"] = "account.detail", "meters", "quota.account"
		}),
	}}), map[string]string{"prog": "program"})
	c, err := ReadContents(path)
	if err != nil {
		t.Fatal(err)
	}
	if got := c.Manifest.Kinds(); !slices.Equal(got, []string{KindProvider, KindPiece}) {
		t.Fatalf("kinds %v, want provider and piece", got)
	}
}

func TestPieceRefusals(t *testing.T) {
	pieces := func(list ...any) map[string]any { return map[string]any{"pieces": list} }
	for name, tc := range map[string]struct {
		edit func(map[string]any)
		want string
	}{
		"bad slot":                {withPieces(true, pieces(piece(func(p map[string]any) { p["slot"] = "sidebar" }))), "slot \"sidebar\" is not a slot that takes pieces"},
		"tray meters":             {withPieces(true, pieces(piece(func(p map[string]any) { p["slot"], p["shape"] = "tray", "meters" }))), "slot \"tray\" only takes \"stat\" pieces"},
		"bad shape":               {withPieces(true, pieces(piece(func(p map[string]any) { p["shape"] = "table" }))), "shape \"table\" is not a piece shape"},
		"program without program": {withPieces(false, pieces(piece(nil))), "its data comes from the package's program, and the package has none"},
		"counter without rules": {withPieces(true, pieces(piece(func(p map[string]any) { p["source"], p["counter"] = "counter", "rule_matches" }))),
			"counter \"rule_matches\" counts the package's rules, and it has none"},
		"quota.account elsewhere": {withPieces(true, pieces(piece(func(p map[string]any) { p["shape"], p["source"] = "meters", "quota.account" }))),
			"source \"quota.account\" gives meters in the account.detail slot"},
		"pieces_version 1": {withPieces(true, map[string]any{"pieces_version": 1, "pieces": []any{piece(nil)}}), "contributes.pieces_version 1 needs a newer pluxy"},
		"duplicate id":     {withPieces(true, pieces(piece(nil), piece(func(p map[string]any) { p["slot"] = "usage.chart" }))), "the id \"today\" is used twice"},
		"more than 32": {withPieces(true, map[string]any{"pieces": func() []any {
			var list []any
			for i := range 33 {
				list = append(list, piece(func(p map[string]any) { p["id"] = "p" + strconv.Itoa(i) }))
			}
			return list
		}()}), "contributes.pieces lists more than 32 pieces"},
		"unknown field": {withPieces(true, pieces(piece(func(p map[string]any) { p["colour"] = "red" }))), "unknown field \"colour\""},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := ReadContents(themePackage(t, tc.edit, map[string]string{"prog": "program"}))
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("error = %v, want one containing %q", err, tc.want)
			}
		})
	}
}

func listens(types, permissions []string) func(map[string]any) {
	return func(m map[string]any) {
		m["protocol"] = []int{0}
		m["programs"] = map[string]string{runtime.GOOS + "/" + runtime.GOARCH: "prog"}
		m["contributes"] = map[string]any{"events": types}
		if permissions != nil {
			m["permissions"] = permissions
		}
	}
}

func TestListenerPackage(t *testing.T) {
	path := themePackage(t, listens([]string{"quota.updated", "core.started", "ext.acme/other.fired"}, []string{"quota.read", "notify"}),
		map[string]string{"prog": "program"})
	c, err := ReadContents(path)
	if err != nil {
		t.Fatal(err)
	}
	m := c.Manifest
	if !slices.Equal(m.Kinds(), []string{KindListener}) || !m.Resident() || !slices.Equal(m.Listens(), []string{"quota.updated", "core.started", "ext.acme/other.fired"}) {
		t.Fatalf("kinds %v, resident %v, listens %v", m.Kinds(), m.Resident(), m.Listens())
	}
	if counts, err := m.ContributionCounts(); err != nil || counts[KindListener] != 3 {
		t.Fatalf("counts = %v, %v", counts, err)
	}
}

func TestThemeFileRefusals(t *testing.T) {
	big := `{"pad": "` + strings.Repeat("x", MaxThemeBytes) + `"}`
	many := map[string]string{}
	for i := range MaxThemes + 1 {
		many["themes/t"+strconv.Itoa(i)+".json"] = "{}"
	}
	for name, tc := range map[string]struct {
		patterns []string
		files    map[string]string
		want     string
	}{
		"matches nothing":    {[]string{"themes/*.json", "extra/*.json"}, twoThemes, `contributes.themes[1] "extra/*.json" matches no file`},
		"not an object":      {nil, map[string]string{"themes/a.json": `[1]`}, "must be one valid UTF-8 JSON object"},
		"two objects":        {nil, map[string]string{"themes/a.json": `{} {}`}, "must be one valid UTF-8 JSON object"},
		"not UTF-8":          {nil, map[string]string{"themes/a.json": "{\"name\": \"\xff\"}"}, "must be one valid UTF-8 JSON object"},
		"too large":          {nil, map[string]string{"themes/a.json": big}, "larger than 256 KiB"},
		"bad file name":      {nil, map[string]string{"themes/Dark.json": `{}`}, "the file name must be"},
		"not .json":          {[]string{"themes/*"}, map[string]string{"themes/a.txt": `{}`}, "the file name must be"},
		"same name twice":    {[]string{"themes/*.json", "more/*.json"}, map[string]string{"themes/a.json": `{}`, "more/a.json": `{}`}, "two theme files are named a.json"},
		"more than 32 files": {nil, many, "matches 33 files, more than 32"},
	} {
		t.Run(name, func(t *testing.T) {
			path := themePackage(t, func(m map[string]any) {
				if tc.patterns != nil {
					m["contributes"] = map[string]any{"themes": tc.patterns}
				}
			}, tc.files)
			if _, err := LoadManifest(path); err != nil {
				t.Fatalf("the manifest itself is valid: %v", err)
			}
			_, err := ReadContents(path)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("error = %v, want one containing %q", err, tc.want)
			}
		})
	}
}

func TestThemeLinkIsRefused(t *testing.T) {
	path := themePackage(t, nil, map[string]string{"themes/a.json": `{}`})
	outside := filepath.Join(t.TempDir(), "secret.json")
	if err := os.WriteFile(outside, []byte(`{"secret": 1}`), 0o600); err != nil {
		t.Fatal(err)
	}
	testenv.Symlink(t, outside, filepath.Join(filepath.Dir(path), "themes", "b.json"))
	if _, err := ReadContents(path); err == nil || !strings.Contains(err.Error(), "not a regular file") {
		t.Fatalf("a linked theme file: %v", err)
	}
}

func TestOlderManifestsIgnoreVersion2Fields(t *testing.T) {
	for _, v := range []int{0, 1} {
		path := writePackage(t, map[string]any{
			"manifest_version": v,
			"contributes":      map[string]any{"hooks": []any{}, "themes": []string{"nowhere/*.json"}},
			"requires":         map[string]any{"anything": true},
			"permissions":      []string{"not-a-permission"},
		}, nil)
		c, err := ReadContents(path)
		if err != nil {
			t.Fatalf("manifest_version %d: %v", v, err)
		}
		if !c.Manifest.Runs() || len(c.Themes) != 0 || !slices.Equal(c.Manifest.Kinds(), []string{KindProvider}) {
			t.Fatalf("manifest_version %d: kinds %v, themes %v", v, c.Manifest.Kinds(), c.Themes)
		}
	}
}

func TestCoreSatisfies(t *testing.T) {
	for _, tc := range []struct {
		core, required string
		want           bool
	}{
		{"0.40.0", "", true},
		{"0.40.0", "0.40.0", true},
		{"v0.41.2", "0.40.10", true},
		{"0.39.9", "0.40.0", false},
		{"0.9.0", "0.10.0", false},
		{"1.0.0", "0.99.99", true},
		{"", "0.40.0", true},
		{"dev", "0.40.0", true},
		{"0.40.0-rc.1", "9.0.0", true},
	} {
		if got := CoreSatisfies(tc.core, tc.required); got != tc.want {
			t.Errorf("CoreSatisfies(%q, %q) = %v, want %v", tc.core, tc.required, got, tc.want)
		}
	}
}

func TestResidentKinds(t *testing.T) {
	for _, tc := range []struct {
		kind string
		want bool
	}{
		{KindProvider, false},
		{KindTheme, false},
		{"", false},
		{KindHook, true},
		{KindStrategy, true},
		{KindVirtualModel, true},
		{KindListener, true},
		{KindCommand, false},
	} {
		if got := resident([]string{KindProvider, tc.kind}); got != tc.want {
			t.Errorf("kinds provider and %q: resident = %v, want %v", tc.kind, got, tc.want)
		}
	}
	if m := (&Manifest{}); m.Resident() {
		t.Error("a manifest with no program and no contributions is resident")
	}
	if m := (&Manifest{ManifestVersion: 1, Kind: KindHook, Protocol: []int{0}, Programs: map[string]string{"linux/amd64": "x"}}); m.Resident() {
		t.Error("a version 1 manifest's free-text kind made its program resident")
	}
}

func rulesPackage(t *testing.T, contributes map[string]any) string {
	t.Helper()
	return themePackage(t, func(m map[string]any) {
		m["id"] = "acme/rules"
		m["title"] = "Acme rules"
		m["contributes"] = contributes
	}, nil)
}

func maskRule(id, match string) map[string]any {
	return map[string]any{"id": id, "phase": "request", "match": match, "replace": "[removed]", "on_error": "pass"}
}

func TestRulesOnlyPackage(t *testing.T) {
	path := rulesPackage(t, map[string]any{
		"rules":           []any{maskRule("mask-key", "sk-planted-[0-9]{10}"), map[string]any{"id": "tag", "phase": "attempt", "set_headers": map[string]any{"X-Team": "blue"}}},
		"rules_budget_ms": 120,
	})
	c, err := ReadContents(path)
	if err != nil {
		t.Fatal(err)
	}
	m := c.Manifest
	if m.Runs() || !slices.Equal(m.Kinds(), []string{KindRules}) {
		t.Fatalf("runs %v, kinds %v", m.Runs(), m.Kinds())
	}
	counts, err := m.ContributionCounts()
	if err != nil || counts[KindRules] != 2 || len(counts) != 1 {
		t.Fatalf("counts = %v, %v", counts, err)
	}
	set, err := m.RuleSet()
	if err != nil || set == nil {
		t.Fatalf("RuleSet = %v, %v", set, err)
	}
	st := set.Status()
	if st.Package != "acme/rules" || st.BudgetMS != 120 || len(st.Rules) != 2 || st.Rules[0].Rule != "mask-key" || st.Rules[1].Rule != "tag" {
		t.Fatalf("status = %+v", st)
	}
}

func TestRulesBudgetDefaultsWhenThePackageGivesNone(t *testing.T) {
	c, err := ReadContents(rulesPackage(t, map[string]any{"rules": []any{maskRule("mask-key", "sk-planted-[0-9]{10}")}}))
	if err != nil {
		t.Fatal(err)
	}
	set, err := c.Manifest.RuleSet()
	if err != nil || set == nil {
		t.Fatalf("RuleSet = %v, %v", set, err)
	}
	if got := set.Status().BudgetMS; got != 50 {
		t.Fatalf("budget = %d ms, want the default 50", got)
	}
}

func TestRuleSetIsNilForAPackageWithNoRules(t *testing.T) {
	for name, path := range map[string]string{
		"themes only": themePackage(t, nil, twoThemes),
	} {
		t.Run(name, func(t *testing.T) {
			c, err := ReadContents(path)
			if err != nil {
				t.Fatal(err)
			}
			set, err := c.Manifest.RuleSet()
			if err != nil || set != nil {
				t.Fatalf("RuleSet = %v, %v, want nil, nil", set, err)
			}
			if counts, _ := c.Manifest.ContributionCounts(); counts[KindRules] != 0 {
				t.Fatalf("counts = %v", counts)
			}
			if slices.Contains(c.Manifest.Kinds(), KindRules) {
				t.Fatalf("kinds = %v", c.Manifest.Kinds())
			}
		})
	}
}

func TestRulesAndThemesInOnePackage(t *testing.T) {
	path := themePackage(t, func(m map[string]any) {
		m["contributes"] = map[string]any{"themes": []string{"themes/*.json"}, "rules": []any{maskRule("mask-key", "sk-planted-[0-9]{10}")}}
	}, twoThemes)
	c, err := ReadContents(path)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(c.Manifest.Kinds(), []string{KindTheme, KindRules}) {
		t.Fatalf("kinds = %v", c.Manifest.Kinds())
	}
	if counts, _ := c.Manifest.ContributionCounts(); counts[KindTheme] != 2 || counts[KindRules] != 1 {
		t.Fatalf("counts = %v", counts)
	}
}

func TestInvalidRulesAreRefusedNamingTheRule(t *testing.T) {
	for name, tc := range map[string]struct {
		contributes map[string]any
		want        []string
	}{
		"bad pattern in the second rule": {
			map[string]any{"rules": []any{maskRule("good", "sk-planted-[0-9]{10}"), maskRule("bad", "sk-([")}},
			[]string{"contributes.rules[1] (bad)", "match is not a valid pattern"},
		},
		"unbounded repeat": {
			map[string]any{"rules": []any{maskRule("loose", "sk-[a-z]+")}},
			[]string{"contributes.rules[0] (loose)", "upper bound"},
		},
		"bad id": {
			map[string]any{"rules": []any{maskRule("Bad Id", "sk-planted-[0-9]{10}")}},
			[]string{"contributes.rules[0] (Bad Id)", "id must be"},
		},
		"unknown field": {
			map[string]any{"rules": []any{map[string]any{"id": "a", "phase": "request", "match": "sk-planted-[0-9]{10}", "replace": "x", "surprise": 1}}},
			[]string{"surprise"},
		},
		"budget out of range": {
			map[string]any{"rules": []any{maskRule("a", "sk-planted-[0-9]{10}")}, "rules_budget_ms": 0},
			[]string{"contributes.rules_budget_ms must be 1 to"},
		},
		"budget without rules": {
			map[string]any{"themes": []string{"themes/*.json"}, "rules_budget_ms": 100},
			[]string{"contributes.rules_budget_ms", "has none"},
		},
	} {
		t.Run(name, func(t *testing.T) {
			path := themePackage(t, func(m map[string]any) { m["contributes"] = tc.contributes }, twoThemes)
			_, err := ReadContents(path)
			if err == nil {
				t.Fatal("the manifest was accepted")
			}
			for _, w := range tc.want {
				if !strings.Contains(err.Error(), w) {
					t.Fatalf("error %q does not contain %q", err, w)
				}
			}
		})
	}
}

func commandsManifest(decls ...any) func(map[string]any) {
	return func(m map[string]any) {
		m["protocol"] = []int{0}
		m["programs"] = map[string]string{runtime.GOOS + "/" + runtime.GOARCH: "prog"}
		m["contributes"] = map[string]any{"commands": decls}
	}
}

func TestCommandsPackage(t *testing.T) {
	path := themePackage(t, commandsManifest(
		map[string]any{"name": "count", "summary": "Counts.", "usage": "[n]", "timeout_seconds": 5},
		map[string]any{"name": "other", "summary": "Does another thing."},
	), map[string]string{"prog": "program"})
	c, err := ReadContents(path)
	if err != nil {
		t.Fatal(err)
	}
	m := c.Manifest
	if !slices.Equal(m.Kinds(), []string{KindCommand}) || m.Resident() {
		t.Fatalf("kinds %v, resident %v; want only %s, not resident", m.Kinds(), m.Resident(), KindCommand)
	}
	if counts, err := m.ContributionCounts(); err != nil || counts[KindCommand] != 2 || len(counts) != 1 {
		t.Fatalf("counts = %v, %v", counts, err)
	}
	decls := m.Contributions().Commands
	if len(decls) != 2 || decls[0].Name != "count" || decls[0].Usage != "[n]" || decls[0].Timeout().Seconds() != 5 || decls[1].Timeout().Seconds() != 600 {
		t.Fatalf("declarations = %+v", decls)
	}
}
