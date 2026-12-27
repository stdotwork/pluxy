package core

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/stdotwork/pluxy/internal/configdoc"
	"github.com/stdotwork/pluxy/management"
)

type historyHarness struct {
	core   *Core
	path   string
	doWith func(method, target, body, client, ifMatch string) *httptest.ResponseRecorder
}

func (h historyHarness) do(method, target, body, client string) *httptest.ResponseRecorder {
	return h.doWith(method, target, body, client, "")
}

func newHistoryHarness(t *testing.T) historyHarness {
	t.Helper()
	path := filepath.Join(t.TempDir(), "config.json")
	cfg := `{"listen": "127.0.0.1:0", "client_keys": ["fake-client-key-1"], "management_key": "mgmt-key"}`
	if err := os.WriteFile(path, []byte(cfg), 0o600); err != nil {
		t.Fatal(err)
	}
	c, err := Start(Options{ConfigPath: path, SafeMode: true})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(c.Stop)
	h := c.Management()
	return historyHarness{core: c, path: path, doWith: func(method, target, body, client, ifMatch string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, management.Prefix+target, strings.NewReader(body))
		req.RemoteAddr = "127.0.0.1:1234"
		req.Header.Set("Authorization", "Bearer mgmt-key")
		req.Header.Set("Content-Type", "application/json")
		if client != "" {
			req.Header.Set(management.ClientHeader, client)
		}
		if ifMatch != "" {
			req.Header.Set("If-Match", ifMatch)
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec
	}}
}

func (h historyHarness) mark(t *testing.T, who, value string) {
	t.Helper()
	err := h.core.writeConfig(who, nil, "marker "+value, h.core.edit(func(d *configdoc.Doc) error {
		return d.Set(configdoc.String(value), "marker")
	}))
	if err != nil {
		t.Fatal(err)
	}
}

func (h historyHarness) entries(t *testing.T) []management.ConfigHistoryEntry {
	t.Helper()
	rec := h.do(http.MethodGet, "/config/history", "", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /config/history = %d (%s)", rec.Code, rec.Body)
	}
	var out management.ConfigHistory
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	return out.Entries
}

func TestConfigHistoryRecordsEveryChangeWithWhoAndRestoresOne(t *testing.T) {
	h := newHistoryHarness(t)
	if got := h.entries(t); len(got) != 1 || got[0].By != "start" || !got[0].Current {
		t.Fatalf("a new core's history = %+v, want its first config, made by start", got)
	}

	h.mark(t, "cli", "one")
	h.mark(t, "panel", "two")
	if rec := h.do(http.MethodPost, "/client-keys", `{"label":"later"}`, "app"); rec.Code != http.StatusCreated {
		t.Fatalf("POST /client-keys = %d (%s)", rec.Code, rec.Body)
	}

	got := h.entries(t)
	var by []string
	for _, e := range got {
		by = append(by, e.By)
	}
	if want := "app panel cli start"; strings.Join(by, " ") != want {
		t.Fatalf("history by %v, newest first, want %s", by, want)
	}
	if !got[0].Current || got[1].Current {
		t.Errorf("current marks %+v, want only the newest", got)
	}
	if got[2].Why != "marker one" {
		t.Errorf("revision %d = %+v", got[2].ID, got[2])
	}

	oneID := got[2].ID
	rec := h.do(http.MethodGet, fmt.Sprintf("/config/history/%d", oneID), "", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("GET revision = %d (%s)", rec.Code, rec.Body)
	}
	var shown management.ConfigHistoryVersion
	if err := json.Unmarshal(rec.Body.Bytes(), &shown); err != nil {
		t.Fatal(err)
	}
	for _, secret := range []string{"fake-client-key-1", "mgmt-key", "later"} {
		if strings.Contains(shown.Content, secret) || strings.Contains(shown.Now, secret) {
			t.Errorf("the shown revision holds %q:\n%s\n%s", secret, shown.Content, shown.Now)
		}
	}
	if !strings.Contains(shown.Content, `"marker":"one"`) || !strings.Contains(shown.Now, `"marker":"two"`) {
		t.Errorf("shown = %q / %q, want marker one then, two now", shown.Content, shown.Now)
	}

	managementKey := h.core.Config().ManagementKey
	rec = h.do(http.MethodPost, fmt.Sprintf("/config/history/%d/restore", oneID), "", "cli")
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"changed":true`) {
		t.Fatalf("restore = %d (%s)", rec.Code, rec.Body)
	}
	b, err := os.ReadFile(h.path)
	if err != nil {
		t.Fatal(err)
	}
	d, err := configdoc.Parse(b, false)
	if err != nil {
		t.Fatal(err)
	}
	if n := d.Get("marker"); n == nil || n.Value != "one" {
		t.Errorf("after restoring, marker is %v in:\n%s", n, b)
	}
	keys, err := d.ClientKeys()
	if err != nil || len(keys) != 2 || keys[0] != "fake-client-key-1" {
		t.Errorf("client keys after restoring = %v, %v; want the two that were there, even the one added after revision %d", keys, err, oneID)
	}
	if now := h.core.Config().ManagementKey; now != managementKey || now == "" {
		t.Errorf("the management key after restoring = %q, want %q", now, managementKey)
	}
	got = h.entries(t)
	if got[0].By != "cli" || got[0].Why != fmt.Sprintf("restored revision %d", oneID) {
		t.Errorf("newest entry after a restore = %+v", got[0])
	}

	rec = h.do(http.MethodPost, fmt.Sprintf("/config/history/%d/restore", got[0].ID), "", "")
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"changed":false`) {
		t.Errorf("restoring what runs now = %d (%s), want 200 with changed false", rec.Code, rec.Body)
	}
	if len(h.entries(t)) != len(got) {
		t.Errorf("restoring what runs now added a revision")
	}

	for _, target := range []string{"/config/history/999", "/config/history/x"} {
		want := http.StatusNotFound
		if strings.HasSuffix(target, "x") {
			want = http.StatusBadRequest
		}
		if rec := h.do(http.MethodGet, target, "", ""); rec.Code != want {
			t.Errorf("GET %s = %d, want %d", target, rec.Code, want)
		}
	}
	rec = h.do(http.MethodPost, "/config/history/999/restore", "", "")
	var missing struct {
		Error struct{ Message string } `json:"error"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &missing); err != nil || missing.Error.Message != "no config revision 999 is kept" {
		t.Errorf("restoring a revision not kept says %q (%v), want the plain message: the CLI adds its own next step and the panel needs none", missing.Error.Message, err)
	}
}

func TestConfigHistoryRestoreChecksTheReviewedVersion(t *testing.T) {
	h := newHistoryHarness(t)
	save := func(days int) {
		t.Helper()
		body := fmt.Sprintf(`{"usage":{"keep_days":%d}}`, days)
		if rec := h.do(http.MethodPatch, "/settings", body, "app"); rec.Code != http.StatusOK {
			t.Fatalf("PATCH /settings = %d (%s)", rec.Code, rec.Body)
		}
	}
	save(7)
	id := h.entries(t)[0].ID
	save(14)
	shown := h.version(t, id)
	if shown.NowHash != onDiskHash(t, h.path) {
		t.Fatal("the preview did not name the current config file")
	}

	save(30)
	saved := onDiskHash(t, h.path)
	target := fmt.Sprintf("/config/history/%d/restore", id)
	rec := h.doWith(http.MethodPost, target, "", "panel", shown.NowHash)
	if rec.Code != http.StatusPreconditionFailed || errorCodeOf(t, rec) != "conflict" {
		t.Fatalf("restore with a stale preview = %d (%s), want 412 conflict", rec.Code, rec.Body)
	}
	if onDiskHash(t, h.path) != saved || h.core.Config().Usage.KeepDaysValue() != 30 {
		t.Fatal("the refused restore changed the saved settings")
	}

	fresh := h.version(t, id)
	rec = h.doWith(http.MethodPost, target, "", "panel", fresh.NowHash)
	if rec.Code != http.StatusOK || h.core.Config().Usage.KeepDaysValue() != 7 {
		t.Fatalf("restore with a fresh preview = %d (%s), want 200 and 7 days", rec.Code, rec.Body)
	}
}

func TestConfigHistorySaysWhatChangedInPlainWords(t *testing.T) {
	h := newHistoryHarness(t)
	if rec := h.do(http.MethodPatch, "/settings", `{"routing":{"strategy":"fill-first"},"usage":{"keep_days":14}}`, "cli"); rec.Code != http.StatusOK {
		t.Fatalf("PATCH /settings = %d (%s)", rec.Code, rec.Body)
	}
	if rec := h.do(http.MethodPost, "/client-keys", `{"label":"later"}`, "panel"); rec.Code != http.StatusCreated {
		t.Fatalf("POST /client-keys = %d (%s)", rec.Code, rec.Body)
	}
	got := h.entries(t)
	if len(got) < 3 {
		t.Fatalf("history = %+v, want the two changes and the start", got)
	}
	if want := "added a client key"; got[0].Why != want {
		t.Errorf("a new client key's reason = %q, want %q", got[0].Why, want)
	}
	if want := "changed routing.strategy, usage.keep_days"; got[1].Why != want {
		t.Errorf("a settings change's reason = %q, want %q", got[1].Why, want)
	}

	older := historyFile{ID: 900, By: "panel", Why: "management API: settings", Format: "json", Content: "{}"}
	b, err := json.Marshal(older)
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(filepath.Dir(h.path), "state", configHistoryFolder)
	if err := os.WriteFile(filepath.Join(dir, historyName(older.ID)), b, 0o600); err != nil {
		t.Fatal(err)
	}
	restored := older
	restored.ID, restored.Why = 901, "restoring config revision 3"
	if b, err = json.Marshal(restored); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, historyName(restored.ID)), b, 0o600); err != nil {
		t.Fatal(err)
	}
	for _, e := range openConfigHistory(filepath.Join(filepath.Dir(h.path), "state")).entries {
		switch e.ID {
		case older.ID:
			if e.Why != "settings" {
				t.Errorf("a revision kept by an older core reads %q, want the reason without its management API prefix", e.Why)
			}
		case restored.ID:
			if e.Why != "restored revision 3" {
				t.Errorf("an older restore reads %q, want %q", e.Why, "restored revision 3")
			}
		}
	}
}

func TestSettingsWhyNamesAFewSettings(t *testing.T) {
	change := func(name string) configdoc.Change { return configdoc.Change{Path: strings.Split(name, ".")} }
	for _, c := range []struct {
		names []string
		want  string
	}{
		{nil, "changed settings"},
		{[]string{"listen"}, "changed listen"},
		{[]string{"a", "b", "a"}, "changed a, b"},
		{[]string{"a", "b", "c", "d", "e"}, "changed a, b, c and 2 more"},
	} {
		var changes []configdoc.Change
		for _, n := range c.names {
			changes = append(changes, change(n))
		}
		if got := settingsWhy(changes); got != c.want {
			t.Errorf("settingsWhy(%v) = %q, want %q", c.names, got, c.want)
		}
	}
}

func TestConfigHistoryKeepsTheLastFiftyAndReadsThemBack(t *testing.T) {
	h := newHistoryHarness(t)
	for i := range configHistoryKeep + 10 {
		h.mark(t, "cli", fmt.Sprint("v", i))
	}
	got := h.entries(t)
	if len(got) != configHistoryKeep {
		t.Fatalf("kept %d revisions, want %d", len(got), configHistoryKeep)
	}
	if got[0].Why != fmt.Sprint("marker v", configHistoryKeep+9) {
		t.Errorf("newest = %+v", got[0])
	}
	dir := filepath.Join(StateDir(h.path), configHistoryFolder)
	names, err := os.ReadDir(dir)
	if err != nil || len(names) != configHistoryKeep {
		t.Fatalf("history folder holds %d files, %v; want %d", len(names), err, configHistoryKeep)
	}
	if runtime.GOOS != "windows" {
		fi, err := os.Stat(filepath.Join(dir, names[0].Name()))
		if err != nil || fi.Mode().Perm() != 0o600 {
			t.Errorf("a history file's mode = %v, %v; want 0600", fi.Mode(), err)
		}
	}
	again := openConfigHistory(StateDir(h.path))
	if list := again.list(func(string, string) string { return "" }); len(list) != configHistoryKeep || list[0].ID != got[0].ID {
		t.Errorf("reading the folder again gives %d revisions, newest %d; want %d, newest %d", len(list), list[0].ID, configHistoryKeep, got[0].ID)
	}
}

func TestConfigHistoryNeverKeepsTheKeys(t *testing.T) {
	h := newHistoryHarness(t)
	h.mark(t, "cli", "x")
	dir := filepath.Join(StateDir(h.path), configHistoryFolder)
	names, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, n := range names {
		b, err := os.ReadFile(filepath.Join(dir, n.Name()))
		if err != nil {
			t.Fatal(err)
		}
		for _, secret := range []string{"fake-client-key-1", "mgmt-key", "client_keys", "management_key"} {
			if strings.Contains(string(b), secret) {
				t.Errorf("%s holds %q:\n%s", n.Name(), secret, b)
			}
		}
	}
}

func TestConfigHistoryOnlyListsReadableRevisions(t *testing.T) {
	h := newHistoryHarness(t)
	value := strings.Repeat(`\`, maxHistoryFile/4)
	err := h.core.writeConfig("cli", nil, "changed marker", h.core.edit(func(d *configdoc.Doc) error {
		return d.Set(configdoc.String(value), "marker")
	}))
	if err != nil {
		t.Fatal(err)
	}
	entries := h.entries(t)
	if len(entries) != 1 || entries[0].Current {
		t.Errorf("want only the previous revision, got %d entries", len(entries))
	}
	for _, e := range entries {
		rec := h.do(http.MethodGet, fmt.Sprintf("/config/history/%d", e.ID), "", "")
		if rec.Code != http.StatusOK {
			t.Errorf("GET listed revision %d = %d", e.ID, rec.Code)
		}
	}
	names, err := os.ReadDir(filepath.Join(StateDir(h.path), configHistoryFolder))
	if err != nil || len(names) != 1 {
		t.Errorf("history files = %v, %v, want only the previous revision", names, err)
	}
	h.mark(t, "cli", "small")
	if got := h.entries(t); len(got) != 2 || !got[0].Current || got[0].Why != "marker small" {
		t.Errorf("history after a small edit = %+v", got)
	}
}

func TestConfigHistoryKeepsARevisionThatOutgrewTheLimitOnDisk(t *testing.T) {
	h := newHistoryHarness(t)
	h.mark(t, "cli", "one")
	id := h.entries(t)[0].ID
	state := StateDir(h.path)
	path := filepath.Join(state, configHistoryFolder, historyName(id))
	if err := os.Truncate(path, maxHistoryFile+1); err != nil {
		t.Fatal(err)
	}
	if got := h.entries(t); len(got) != 1 || got[0].Current {
		t.Errorf("history after revision %d grew too large = %+v", id, got)
	}
	for _, method := range []string{http.MethodGet, http.MethodPost} {
		url := fmt.Sprintf("/config/history/%d", id)
		if method == http.MethodPost {
			url += "/restore"
		}
		rec := h.do(method, url, "", "")
		if rec.Code != http.StatusInternalServerError || !strings.Contains(rec.Body.String(), "too large") {
			t.Errorf("%s %s = %d (%s)", method, url, rec.Code, rec.Body)
		}
	}
	again := openConfigHistory(state)
	data := []byte(`{"marker":"two"}`)
	again.record(data, false, fileHash(data), "cli", "next", nil)
	if fi, err := os.Stat(path); err != nil || fi.Size() != maxHistoryFile+1 {
		t.Errorf("a later save replaced the oversized revision: %v, %v", fi, err)
	}
	if got := again.list(func(string, string) string { return "" }); len(got) != 2 || got[0].ID <= id {
		t.Errorf("history after restart and another save = %+v", got)
	}
}

func TestConfigHistoryPrunesEvenWhenOnlyTheBeforeVersionFits(t *testing.T) {
	state := t.TempDir()
	h := openConfigHistory(state)
	for _, content := range looks(configHistoryKeep) {
		h.recordChange(management.HistoryAppearance, "", nil, content, "panel", "density", nil)
	}
	before := []byte(`{"density":"compact"}`)
	after := []byte(`{"theme":"` + strings.Repeat("&", maxHistoryFile/6) + `"}`)
	h.recordChange(management.HistoryAppearance, "", before, after, "panel", "theme", nil)
	for _, history := range []*configHistory{h, openConfigHistory(state)} {
		got := lookEntries(history)
		if len(got) != configHistoryKeep || got[0].Hash != fileHash(before) {
			t.Errorf("kept %d entries, want %d ending with the settings before the large change", len(got), configHistoryKeep)
		}
	}
	small := []byte(`{"density":"comfortable"}`)
	h.recordChange(management.HistoryAppearance, "", after, small, "panel", "density", nil)
	if got := lookEntries(h); len(got) != configHistoryKeep || got[0].Hash != fileHash(small) {
		t.Error("the next small change was not kept")
	}
}

func TestConfigHistoryPruningPreservesOversizedRevisions(t *testing.T) {
	for _, index := range []int{0, configHistoryKeep / 2, configHistoryKeep - 1} {
		t.Run(fmt.Sprint(index), func(t *testing.T) {
			state := t.TempDir()
			h := openConfigHistory(state)
			record := func(i int) {
				data := fmt.Appendf(nil, `{"marker":%d}`, i)
				h.record(data, false, fileHash(data), "cli", "marker", nil)
			}
			for i := range configHistoryKeep {
				record(i)
			}
			list := func(h *configHistory) []management.ConfigHistoryEntry {
				return h.list(func(string, string) string { return "" })
			}
			before := list(h)
			if len(before) != configHistoryKeep {
				t.Fatalf("started with %d revisions, want %d", len(before), configHistoryKeep)
			}
			id := before[index].ID
			path := filepath.Join(state, configHistoryFolder, historyName(id))
			if err := os.Truncate(path, maxHistoryFile+1); err != nil {
				t.Fatal(err)
			}
			record(configHistoryKeep)
			for _, history := range []*configHistory{h, openConfigHistory(state)} {
				got := list(history)
				if len(got) != configHistoryKeep || got[0].ID <= before[0].ID {
					t.Errorf("got %d readable revisions, want %d and a new ID", len(got), configHistoryKeep)
				}
			}
			if info, err := os.Stat(path); err != nil || info.Size() != maxHistoryFile+1 {
				t.Errorf("pruning removed or replaced oversized revision %d: %v", id, err)
			}
		})
	}
}
