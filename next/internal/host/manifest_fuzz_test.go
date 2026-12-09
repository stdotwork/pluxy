package host

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
)

func insideDir(dir, path string) bool {
	rel, err := filepath.Rel(dir, path)
	return err == nil && filepath.IsLocal(rel)
}

func FuzzParseManifest(f *testing.F) {
	platform := runtime.GOOS + "/" + runtime.GOARCH
	ui := `"ui":{"version":0,"dir":"ui","permissions":["config.read"],"pages":[{"id":"main","title":"Main","short":"Main","path":"index.html"}]}`
	config := `"config":{"version":0,"schema":{"type":"object","properties":{"a":{"type":"boolean"}}}}`
	for _, s := range []string{
		`{"manifest_version":0,"id":"pub/ext","version":"1.0.0","protocol":[0],"programs":{"` + platform + `":"prog"}}`,
		`{"manifest_version":0,"id":"pub/ext","version":"1.0.0","protocol":[0],"programs":{"` + platform + `":"prog"},` + ui + `,` + config + `}`,
		`{"manifest_version":1,"id":"pub/ext","version":"1.0.0","protocol":[0],"programs":{"` + platform + `":"bin/prog"},"app":{}}`,
		`{"manifest_version":2,"id":"pub/ext","version":"1.0.0","title":"Ext","summary":"Does a thing."}`,
		`{"manifest_version":2,"id":"pub/ext","version":"1.0.0","protocol":[0],"programs":{"` + platform + `":"prog"},"permissions":["usage.read","notify"],` + ui + `}`,
		`{"manifest_version":2,"id":"pub/ext","version":"1.0.0","contributes":{"routing":{"models":[{"id":"auto","title":"Auto","summary":"Picks.","needs":["prompt"]}]}}}`,
		`{"manifest_version":0,"id":"pub/ext","version":"1.0.0","protocol":[0],"programs":{"` + platform + `":"../prog"}}`,
		`{"manifest_version":0,"id":"pub/ext","version":"1.0.0","protocol":[0],"programs":{"` + platform + `":"/abs"}}`,
		`{"manifest_version":0,"id":"pub/ext","version":"1.0.0","protocol":[0],"programs":{"` + platform + `":"a\\..\\..\\b"},"ui":{"version":0,"dir":"..","pages":[]}}`,
		`{"manifest_version":0,"id":"pub/ext","version":"1.0.0","protocol":[0],"programs":{"` + platform + `":"prog"},"ui":{"version":0,"dir":"../x","pages":[{"id":"main","title":"Main","short":"Main","path":"index.html"}]}}`,
		`{"manifest_version":3,"id":"pub/ext","version":"1"}`,
		`{"manifest_version":0,"id":"no","version":"1"}`,
		`{nope`, `null`, `[]`, ``,
	} {
		f.Add([]byte(s))
	}
	dir := filepath.Join(os.TempDir(), "pluxy-fuzz-package")
	f.Fuzz(func(t *testing.T, data []byte) {
		m, err := ParseManifest(data, dir)
		if err != nil {
			if strings.Contains(err.Error(), dir) {
				t.Fatalf("%q: error %q names the package folder", data, err)
			}
			return
		}
		if !ValidID(m.ID) || !ValidVersion(m.Version) {
			t.Fatalf("%q: accepted id %q version %q", data, m.ID, m.Version)
		}
		for plat, prog := range m.Programs {
			if !insideDir(dir, filepath.Join(dir, filepath.FromSlash(prog))) {
				t.Fatalf("%q: accepted program %q for %s that leaves the package folder", data, prog, plat)
			}
		}
		if p, err := m.Program(); err == nil && !insideDir(dir, p) {
			t.Fatalf("%q: Program() = %q is outside the package folder", data, p)
		}
		if m.UI != nil {
			if ui := m.UIDir(); !insideDir(dir, ui) {
				t.Fatalf("%q: UIDir() = %q is outside the package folder", data, ui)
			}
			for _, p := range m.UI.Pages {
				if !strings.HasSuffix(p.Path, ".html") || !insideDir(filepath.Join(dir, "ui"), filepath.Join(dir, "ui", filepath.FromSlash(p.Path))) {
					t.Fatalf("%q: accepted page path %q", data, p.Path)
				}
			}
		}
		if perms := m.AllPermissions(); !slices.IsSorted(perms) || len(slices.Compact(slices.Clone(perms))) != len(perms) {
			t.Fatalf("%q: AllPermissions() = %v is not sorted and free of repeats", data, perms)
		}
		if (m.Settings() != nil) != (m.Config != nil) {
			t.Fatalf("%q: Settings() = %v with Config %v", data, m.Settings(), m.Config)
		}
		m.ReadsPrompt()
		out, err := json.Marshal(m)
		if err != nil {
			t.Fatalf("%q: Marshal: %v", data, err)
		}
		back, err := ParseManifest(out, dir)
		if err != nil {
			t.Fatalf("%q: the marshalled manifest %q is refused: %v", data, out, err)
		}
		if out2, err := json.Marshal(back); err != nil || !bytes.Equal(out, out2) {
			t.Fatalf("%q: marshalling does not hold still: %q then %q", data, out, out2)
		}
	})
}
