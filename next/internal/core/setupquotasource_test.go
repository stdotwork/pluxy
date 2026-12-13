package core

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stdotwork/pluxy/next/management"
)

func TestWriteT3CodeSource(t *testing.T) {
	src := &t3CodeSource{Kind: "http", Label: "pluxy", URL: "http://127.0.0.1:8317/v0/quota", ManagementKey: "pq-key", Enabled: true}
	for _, tc := range []struct {
		name, before string
		missing      bool
		change       string
		refused      string
	}{
		{name: "no file", missing: true, change: management.ClientFileCreated},
		{name: "empty file", before: "", change: management.ClientFileChanged},
		{name: "settings", before: `{"zeta":1,"alpha":{"b":2},"usageLimitSources":null}`, change: management.ClientFileChanged},
		{name: "other sources", before: `{"usageLimitSources":{"hub":{"kind":"cliproxy","url":"http://hub"}},"theme":"dark"}`, change: management.ClientFileChanged},
		{name: "not an object", before: `[1]`, refused: "not a JSON object"},
		{name: "broken", before: `{"a":`, refused: "not a JSON object"},
		{name: "sources not an object", before: `{"usageLimitSources":[]}`, refused: "usageLimitSources is not a JSON object"},
		{name: "two objects", before: `{} {}`, refused: "not a JSON object"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "settings.json")
			if !tc.missing {
				if err := os.WriteFile(path, []byte(tc.before), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			change, err := writeT3CodeSource(path, src, false)
			if tc.refused != "" {
				if err == nil || !strings.Contains(err.Error(), tc.refused) {
					t.Fatalf("err = %v, want %q", err, tc.refused)
				}
				if b, _ := os.ReadFile(path); string(b) != tc.before {
					t.Errorf("a refused write changed the file to %s", b)
				}
				return
			}
			if err != nil || change != tc.change {
				t.Fatalf("change %q, err %v; want %q", change, err, tc.change)
			}
			got, err := readT3CodeSource(path)
			if err != nil || got == nil || *got != *src {
				t.Fatalf("read back %+v, %v", got, err)
			}
			b, _ := os.ReadFile(path)
			var before, after map[string]json.RawMessage
			_ = json.Unmarshal([]byte(tc.before), &before)
			if err := json.Unmarshal(b, &after); err != nil {
				t.Fatal(err)
			}
			for k := range before {
				if k != "usageLimitSources" && string(compact(t, before[k])) != string(compact(t, after[k])) {
					t.Errorf("%s changed: %s -> %s", k, before[k], after[k])
				}
			}
			if strings.Contains(tc.before, `"hub"`) && !strings.Contains(string(b), `"hub"`) {
				t.Errorf("another source was lost:\n%s", b)
			}
			if tc.before != "" && strings.Index(string(b), `"zeta"`) > strings.Index(string(b), `"alpha"`) {
				t.Errorf("the order of the settings changed:\n%s", b)
			}
			st, _ := os.Stat(path)
			if want := map[bool]os.FileMode{true: 0o600, false: 0o644}[tc.missing]; st.Mode().Perm() != want {
				t.Errorf("mode %v, want %v", st.Mode().Perm(), want)
			}

			if change, err := writeT3CodeSource(path, src, false); err != nil || change != management.ClientFileUnchanged {
				t.Errorf("again: %q %v", change, err)
			}
			if change, err := writeT3CodeSource(path, nil, false); err != nil || change != management.ClientFileRemoved {
				t.Errorf("remove: %q %v", change, err)
			}
			if got, _ := readT3CodeSource(path); got != nil {
				t.Errorf("still there: %+v", got)
			}
			if change, err := writeT3CodeSource(path, nil, false); err != nil || change != management.ClientFileUnchanged {
				t.Errorf("remove again: %q %v", change, err)
			}
		})
	}
}

func TestWriteT3CodeSourceKeepsStoredKey(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings.json")
	stored := `{"usageLimitSources":{"pluxy":{"kind":"http","label":"pluxy","url":"http://127.0.0.1:8317/v0/quota","managementKey":"` + t3CodeStoredSecret + `","enabled":true}}}`
	if err := os.WriteFile(path, []byte(stored), 0o600); err != nil {
		t.Fatal(err)
	}
	src := &t3CodeSource{Kind: "http", Label: "pluxy", URL: "http://127.0.0.1:8317/v0/quota", ManagementKey: "pq-key", Enabled: true}
	if change, err := writeT3CodeSource(path, src, true); err != nil || change != management.ClientFileUnchanged {
		t.Errorf("kept key: %q %v", change, err)
	}
	if change, err := writeT3CodeSource(path, src, false); err != nil || change != management.ClientFileChanged {
		t.Errorf("new key: %q %v", change, err)
	}
	moved := *src
	moved.URL = "http://127.0.0.1:9999/v0/quota"
	if err := os.WriteFile(path, []byte(stored), 0o600); err != nil {
		t.Fatal(err)
	}
	if change, err := writeT3CodeSource(path, &moved, true); err != nil || change != management.ClientFileChanged {
		t.Errorf("moved core: %q %v", change, err)
	}
}

func compact(t *testing.T, raw json.RawMessage) []byte {
	t.Helper()
	var v any
	if err := json.Unmarshal(raw, &v); err != nil {
		t.Fatal(err)
	}
	b, _ := json.Marshal(v)
	return b
}
