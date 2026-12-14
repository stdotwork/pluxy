package core

import (
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/stdotwork/pluxy/next/internal/testenv"
	"github.com/stdotwork/pluxy/next/management"
)

const testQuotaURL = "http://127.0.0.1:8317/v0/quota"

var ownRecord = &quotaSourceRecord{Tool: t3CodeTool, KeyID: "k1"}

func put(key string) sourceEdit { return connectEdit(ownRecord, testQuotaURL, key, false) }

func remove(json.RawMessage, bool) (json.RawMessage, bool, error) { return nil, true, nil }

func TestEditT3CodeSource(t *testing.T) {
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
		{name: "comment", before: "{\n  // mine\n  \"theme\": \"dark\"\n}", refused: "not a JSON object"},
		{name: "trailing comma", before: `{"theme":"dark",}`, refused: "not a JSON object"},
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
			change, err := editT3CodeSource(path, put("pq-key"))
			if tc.refused != "" {
				if err == nil || !strings.Contains(err.Error(), tc.refused) {
					t.Fatalf("err = %v, want %q", err, tc.refused)
				}
				if b, _ := os.ReadFile(path); string(b) != tc.before {
					t.Errorf("a refused write changed the file to %s", b)
				}
				if _, err := readT3CodeSource(path); err == nil {
					t.Error("reading the file passed")
				}
				return
			}
			if err != nil || change != tc.change {
				t.Fatalf("change %q, err %v; want %q", change, err, tc.change)
			}
			got, err := readT3CodeSource(path)
			if err != nil || !got.readsFrom(testQuotaURL) || got.key() != "pq-key" || got.Label != t3CodeSourceLabel {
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
			if ok, err := testenv.PrivateFile(path); err != nil || !ok {
				t.Errorf("a settings file that holds pluxy's key is not private (%v)", err)
			}

			if change, err := editT3CodeSource(path, put("pq-key")); err != nil || change != management.ClientFileUnchanged {
				t.Errorf("again: %q %v", change, err)
			}
			if change, err := editT3CodeSource(path, remove); err != nil || change != management.ClientFileRemoved {
				t.Errorf("remove: %q %v", change, err)
			}
			if !tc.missing && runtime.GOOS != "windows" {
				if st, _ := os.Stat(path); st.Mode().Perm() != 0o600 {
					t.Errorf("mode after remove %v, want it to stay as the connect left it, 0600", st.Mode().Perm())
				}
			}
			if got, _ := readT3CodeSource(path); got != nil {
				t.Errorf("still there: %+v", got)
			}
		})
	}
}

func TestConnectEdit(t *testing.T) {
	entry := func(fields string) json.RawMessage { return json.RawMessage(`{` + fields + `}`) }
	mine := `"kind":"http","label":"pluxy","url":"` + testQuotaURL + `"`
	for _, tc := range []struct {
		name    string
		rec     *quotaSourceRecord
		old     json.RawMessage
		keyKept bool
		write   bool
		code    int
	}{
		{name: "nothing there", write: true},
		{name: "the same", rec: ownRecord, old: entry(mine + `,"managementKey":"pq-key","enabled":true`)},
		{name: "enabled left out", rec: ownRecord, old: entry(mine + `,"managementKey":"pq-key"`)},
		{name: "turned off", rec: ownRecord, old: entry(mine + `,"managementKey":"pq-key","enabled":false`), write: true},
		{name: "stored by T3 Code, same key", rec: ownRecord, old: entry(mine + `,"managementKey":"` + t3CodeStoredSecret + `"`), keyKept: true},
		{name: "stored by T3 Code, new key", rec: ownRecord, old: entry(mine + `,"managementKey":"` + t3CodeStoredSecret + `"`), write: true},
		{name: "core moved", rec: ownRecord, old: entry(`"kind":"http","label":"pluxy","url":"http://127.0.0.1:9/v0/quota","managementKey":"pq-key"`), write: true},
		{name: "ours by address, no record", old: entry(mine + `,"managementKey":"pq-old"`), write: true},
		{name: "someone else's", old: entry(`"kind":"cliproxy","url":"http://hub.example","managementKey":"m"`), code: http.StatusConflict},
		{name: "not an object", old: json.RawMessage(`"x"`), code: http.StatusConflict},
		{name: "key from a secret provider", rec: ownRecord, old: entry(mine + `,"managementKey":{"provider":"onepassword","key":"op://x"}`), code: http.StatusConflict},
	} {
		t.Run(tc.name, func(t *testing.T) {
			next, write, err := connectEdit(tc.rec, testQuotaURL, "pq-key", tc.keyKept)(tc.old, tc.old != nil)
			var ee *editError
			switch {
			case tc.code != 0:
				if !errors.As(err, &ee) || ee.status != tc.code || write {
					t.Fatalf("err %v, write %v; want %d", err, write, tc.code)
				}
				return
			case err != nil || write != tc.write:
				t.Fatalf("write %v, err %v; want write %v", write, err, tc.write)
			}
			if write {
				s, ok := decodeT3CodeSource(next)
				if !ok || !s.readsFrom(testQuotaURL) || s.key() != "pq-key" {
					t.Errorf("wrote %s", next)
				}
			}
			if _, write, err := connectEdit(tc.rec, testQuotaURL, "", false)(tc.old, tc.old != nil); write || err != nil {
				t.Errorf("the check before making a key: write %v, err %v", write, err)
			}
		})
	}
}

func TestEditT3CodeSourceThroughALinkedFolder(t *testing.T) {
	real := t.TempDir()
	linked := filepath.Join(t.TempDir(), "userdata")
	testenv.Symlink(t, real, linked)
	path := filepath.Join(linked, "settings.json")
	if change, err := editT3CodeSource(path, put("pq-key")); err != nil || change != management.ClientFileCreated {
		t.Fatalf("change %q, err %v", change, err)
	}
	if got, err := readT3CodeSource(filepath.Join(real, "settings.json")); err != nil || got.key() != "pq-key" {
		t.Errorf("the file in the linked folder: %+v %v", got, err)
	}
	if fi, err := os.Lstat(linked); err != nil || fi.Mode()&os.ModeSymlink == 0 {
		t.Errorf("the link was replaced (%v)", err)
	}
}

func TestEditT3CodeSourceKeepsAWriteMadeMeanwhile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings.json")
	if err := os.WriteFile(path, []byte(`{"theme":"dark"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { beforeT3CodeRename = func() {} })
	writes := 0
	beforeT3CodeRename = func() {
		if writes++; writes == 1 {
			_ = os.WriteFile(path, []byte(`{"theme":"light"}`), 0o600)
		}
	}
	if change, err := editT3CodeSource(path, put("pq-key")); err != nil || change != management.ClientFileChanged {
		t.Fatalf("change %q, err %v", change, err)
	}
	b, _ := os.ReadFile(path)
	if !strings.Contains(string(b), `"light"`) || !strings.Contains(string(b), "pq-key") {
		t.Errorf("file = %s, want the other write and the source", b)
	}

	beforeT3CodeRename = func() { writes++; _ = os.WriteFile(path, []byte(`{"n":`+string(rune('0'+writes%10))+`}`), 0o600) }
	if _, err := editT3CodeSource(path, remove); !errors.Is(err, errFileChanged) {
		t.Errorf("a file that keeps changing: err = %v, want errFileChanged", err)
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
