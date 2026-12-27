package core

import (
	"encoding/json"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/stdotwork/pluxy/internal/keptfile"
	"github.com/stdotwork/pluxy/management"
)

const olderFormats = "testdata/older"

const olderFormatConfig = `{"listen":"127.0.0.1:8317","client_keys":["fake-client-key-1","sk-FIXTUREKEYOLDFORMAT00000000"],"management_key":"mgmt-key","client_key_labels":{"05398346d4328c0e62aab257":"Claude Code"}}`

func copyFixtureTree(t *testing.T, from, to string, mode fs.FileMode) {
	t.Helper()
	err := filepath.WalkDir(from, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		rel, _ := filepath.Rel(from, path)
		b, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		dst := filepath.Join(to, rel)
		if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
			return err
		}
		if err := os.WriteFile(dst, b, mode); err != nil {
			return err
		}
		return os.Chmod(dst, mode)
	})
	if err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
}

func startWithClientTools(t *testing.T, cfgPath string) string {
	t.Helper()
	c, err := Start(Options{ConfigPath: cfgPath, SafeMode: true})
	if err != nil {
		t.Fatal(err)
	}
	installClientTools(t, c.Management())
	id := c.keyID("sk-FIXTUREKEYOLDFORMAT00000000")
	c.Stop()
	return id
}

var recordedKeyID = regexp.MustCompile(`"key_id": "[0-9a-f]+"`)

func placeEarlierRecord(t *testing.T, fixture, cfgPath, tool, keyID string) {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(fixture, "state", "tools", tool+".json"))
	if err != nil {
		t.Fatal(err)
	}
	if !recordedKeyID.Match(b) {
		t.Fatalf("the fixture has no key ID: %s", b)
	}
	b = recordedKeyID.ReplaceAll(b, []byte(`"key_id": "`+keyID+`"`))
	writeTestFile(t, filepath.Join(StateDir(cfgPath), "tools", tool+".json"), string(b))
}

func waitForRecordFormat(t *testing.T, path string, format int) {
	t.Helper()
	deadline := time.Now().Add(30 * time.Second)
	for {
		var r toolRecord
		if b, err := os.ReadFile(path); err == nil && json.Unmarshal(b, &r) == nil && r.Format == format {
			return
		}
		if time.Now().After(deadline) {
			b, _ := os.ReadFile(path)
			t.Fatalf("%s did not reach format %d: %s", path, format, b)
		}
		time.Sleep(50 * time.Millisecond)
	}
}

func waitForNoFile(t *testing.T, path string) {
	t.Helper()
	deadline := time.Now().Add(30 * time.Second)
	for {
		_, err := os.Stat(path)
		if os.IsNotExist(err) {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("%s is still there: %v", path, err)
		}
		time.Sleep(50 * time.Millisecond)
	}
}

func TestToolRecordsOfAnEarlierPluxyAreCarriedOverOnStart(t *testing.T) {
	cases := []struct {
		name, tool, file string
		mode             fs.FileMode
	}{
		{name: "claude-code-edited", tool: "claude-code", file: ".claude/settings.json", mode: 0o644},
		{name: "claude-code-fresh", tool: "claude-code", file: ".claude/settings.json", mode: 0o600},
		{name: "codex-edited", tool: "codex", file: ".codex/config.toml", mode: 0o600},
		{name: "codex-fresh", tool: "codex", file: ".codex/config.toml", mode: 0o600},
	}
	if runtime.GOOS == "windows" {
		t.Skip("the fixtures' file modes are Unix ones")
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			fixture := filepath.Join(olderFormats, "tool-record-0", tc.name)
			home := connectHome(t)
			cfgPath := filepath.Join(t.TempDir(), "config.json")
			writeTestFile(t, cfgPath, olderFormatConfig)
			keyID := startWithClientTools(t, cfgPath)

			copyFixtureTree(t, filepath.Join(fixture, "home"), home, tc.mode)
			record := filepath.Join(StateDir(cfgPath), "tools", tc.tool+".json")
			placeEarlierRecord(t, fixture, cfgPath, tc.tool, keyID)
			connected, err := os.ReadFile(filepath.Join(home, filepath.FromSlash(tc.file)))
			if err != nil {
				t.Fatal(err)
			}

			c, err := Start(Options{ConfigPath: cfgPath, SafeMode: true})
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(c.Stop)
			waitForRecordFormat(t, record, toolRecordFormat)
			h := c.Management()

			if b, _ := os.ReadFile(filepath.Join(home, filepath.FromSlash(tc.file))); string(b) != string(connected) {
				t.Errorf("carrying the record over changed %s:\n%s", tc.file, b)
			}
			var kept toolRecord
			b, _ := os.ReadFile(record)
			if err := json.Unmarshal(b, &kept); err != nil || kept.Tool != tc.tool || len(kept.Files) != 0 || kept.KeyID != keyID || kept.AddonInstalled {
				t.Errorf("the carried-over record = %s (%v)", b, err)
			}

			code, reply, body := connectCall(t, h, "disconnect", tc.tool)
			if code != http.StatusOK || len(reply.Files) == 0 {
				t.Fatalf("disconnect = %d %s", code, body)
			}
			if !reply.KeyRemoved {
				t.Errorf("the client key the earlier pluxy made was not removed: %s", body)
			}
			before, err := os.ReadFile(filepath.Join(fixture, "before", filepath.FromSlash(tc.file)))
			after, readErr := os.ReadFile(filepath.Join(home, filepath.FromSlash(tc.file)))
			switch {
			case err == nil:
				if readErr != nil || string(after) != string(before) {
					t.Errorf("disconnect left %s as\n%s\nwant what the file was before the earlier pluxy connected it:\n%s (%v)", tc.file, after, before, readErr)
				}
				if reply.Files[0].Change != "restored" {
					t.Errorf("disconnect says %+v, want restored", reply.Files)
				}
			default:
				if !os.IsNotExist(readErr) {
					t.Errorf("disconnect left %s, which did not exist before: %s", tc.file, after)
				}
			}
			if _, err := os.Stat(record); !os.IsNotExist(err) {
				t.Errorf("the record is still there after disconnect: %v", err)
			}
		})
	}
}

func TestEditsMadeAfterAnEarlierPluxyConnectedAreKept(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the fixtures' file modes are Unix ones")
	}
	fixture := filepath.Join(olderFormats, "tool-record-0", "claude-code-edited")
	home := connectHome(t)
	cfgPath := filepath.Join(t.TempDir(), "config.json")
	writeTestFile(t, cfgPath, olderFormatConfig)
	keyID := startWithClientTools(t, cfgPath)
	copyFixtureTree(t, filepath.Join(fixture, "home"), home, 0o644)
	record := filepath.Join(StateDir(cfgPath), "tools", "claude-code.json")
	placeEarlierRecord(t, fixture, cfgPath, "claude-code", keyID)
	settings := filepath.Join(home, ".claude", "settings.json")
	b, _ := os.ReadFile(settings)
	edited := strings.Replace(string(b), `"model": "opus",`, `"model": "opus",`+"\n  \"theme\": \"dark\",", 1)
	if edited == string(b) {
		t.Fatalf("the fixture has no model line to edit after:\n%s", b)
	}
	writeTestFile(t, settings, edited)

	c, err := Start(Options{ConfigPath: cfgPath, SafeMode: true})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(c.Stop)
	waitForRecordFormat(t, record, toolRecordFormat)

	code, reply, body := connectCall(t, c.Management(), "disconnect", "claude-code")
	if code != http.StatusOK || len(reply.Files) != 1 || reply.Files[0].Change != "merged" {
		t.Fatalf("disconnect = %d %s, want the file merged", code, body)
	}
	after, _ := os.ReadFile(settings)
	var got map[string]any
	if err := json.Unmarshal(after, &got); err != nil || got["theme"] != "dark" || got["model"] != "opus" || got["env"] != nil {
		t.Errorf("disconnect left %s, want the edit kept and pluxy's settings gone", after)
	}
}

func TestARecordSetAsideByAnEarlierPluxyIsCarriedOver(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the fixtures' file modes are Unix ones")
	}
	fixture := filepath.Join(olderFormats, "tool-record-0", "codex-edited")
	home := connectHome(t)
	cfgPath := filepath.Join(t.TempDir(), "config.json")
	writeTestFile(t, cfgPath, olderFormatConfig)
	keyID := startWithClientTools(t, cfgPath)
	copyFixtureTree(t, filepath.Join(fixture, "home"), home, 0o600)
	tools := filepath.Join(StateDir(cfgPath), "tools")
	placeEarlierRecord(t, fixture, cfgPath, "codex", keyID)
	if err := os.Rename(filepath.Join(tools, "codex.json"), filepath.Join(tools, "codex"+earlierRecordSuffix)); err != nil {
		t.Fatal(err)
	}

	c, err := Start(Options{ConfigPath: cfgPath, SafeMode: true})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(c.Stop)
	waitForRecordFormat(t, filepath.Join(tools, "codex.json"), toolRecordFormat)
	waitForNoFile(t, filepath.Join(tools, "codex"+earlierRecordSuffix))
	code, _, body := connectCall(t, c.Management(), "disconnect", "codex")
	original, _ := os.ReadFile(filepath.Join(fixture, "before", ".codex", "config.toml"))
	after, _ := os.ReadFile(filepath.Join(home, ".codex", "config.toml"))
	if code != http.StatusOK || string(after) != string(original) {
		t.Errorf("disconnect = %d %s; the file reads\n%s\nwant\n%s", code, body, after, original)
	}
}

func TestASetAsideRecordIsDroppedOnceTheToolIsConnectedAgain(t *testing.T) {
	connectHome(t)
	cfgPath := filepath.Join(t.TempDir(), "config.json")
	writeTestFile(t, cfgPath, olderFormatConfig)
	tools := filepath.Join(StateDir(cfgPath), "tools")
	writeTestFile(t, filepath.Join(tools, "codex.json"), `{"format":1,"tool":"codex","at":"2026-12-10T00:00:00Z","addon_installed":true}`)
	writeTestFile(t, filepath.Join(tools, "codex"+earlierRecordSuffix), `{"format":0,"tool":"codex","at":"2026-12-01T00:00:00Z","files":[]}`)
	c, err := Start(Options{ConfigPath: cfgPath, SafeMode: true})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(c.Stop)
	deadline := time.Now().Add(10 * time.Second)
	for {
		if _, err := os.Stat(filepath.Join(tools, "codex"+earlierRecordSuffix)); os.IsNotExist(err) {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the set-aside record of a tool connected again is still there")
		}
		time.Sleep(50 * time.Millisecond)
	}
	if _, err := os.Stat(filepath.Join(tools, "codex.json")); err != nil {
		t.Errorf("the current record went with it: %v", err)
	}
}

func TestSwitchRecordOfFormat1IsSavedAsFormat2(t *testing.T) {
	cfgPath := filepath.Join(t.TempDir(), "config.json")
	writeTestFile(t, cfgPath, olderFormatConfig)
	b, err := os.ReadFile(filepath.Join(olderFormats, "switch-1", "cpa-switch.json"))
	if err != nil {
		t.Fatal(err)
	}
	record := filepath.Join(StateDir(cfgPath), switchFileName)
	writeTestFile(t, record, string(b))
	c, err := Start(Options{ConfigPath: cfgPath, SafeMode: true})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(c.Stop)
	var saved switchRecord
	got, _ := os.ReadFile(record)
	if err := json.Unmarshal(got, &saved); err != nil || saved.Format != switchFileFormat {
		t.Fatalf("the record after start = %s (%v), want format %d", got, err, switchFileFormat)
	}
	if saved.Config != "/home/person/cliproxyapi/config.yaml" || saved.AuthDir != "/home/person/.cli-proxy-api" || saved.Address != "127.0.0.1:8317" ||
		saved.CPA == nil || saved.CPA.Exe != "/usr/local/bin/cli-proxy-api" || len(saved.Accounts) != 1 || saved.Accounts[0].File != "codex-a.json" || saved.Accounts[0].Seen != "" {
		t.Errorf("the migrated record lost what it kept: %s", got)
	}
	if rec, err := c.loadSwitch(); err != nil || rec == nil || rec.Format != switchFileFormat {
		t.Errorf("loadSwitch = %+v, %v", rec, err)
	}
}

func TestRoutingFileWithNoVersionIsSavedAsVersion1(t *testing.T) {
	cfgPath := filepath.Join(t.TempDir(), "config.json")
	writeTestFile(t, cfgPath, servingCore)
	b, err := os.ReadFile(filepath.Join(olderFormats, "routing-0", "routing.json"))
	if err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(StateDir(cfgPath), routingFile)
	writeTestFile(t, file, string(b))
	if strings.Contains(string(b), `"v"`) {
		t.Fatalf("the fixture is not an unversioned file: %s", b)
	}
	c, err := Start(Options{ConfigPath: cfgPath, SafeMode: true})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(c.Stop)
	got, _ := os.ReadFile(file)
	var doc routingDoc
	if err := json.Unmarshal(got, &doc); err != nil || doc.V != routingVersion {
		t.Fatalf("routing.json after start = %s (%v), want version %d", got, err, routingVersion)
	}
	if len(doc.Blocks) != 2 || doc.Blocks[0].Account != "acc-1" && doc.Blocks[1].Account != "acc-1" {
		t.Errorf("the blocks the old file held are %+v after the migration, want both kept", doc.Blocks)
	}
	if _, err := os.Stat(keptfile.Aside(file)); !os.IsNotExist(err) {
		t.Errorf("the old file was moved aside as unreadable: %v", err)
	}
}

func TestPiMigrationDoesNotUndoDisconnect(t *testing.T) {
	home := connectHome(t)
	c, h := startConnectCore(t, servingCore)
	migrate := installStoppableAddon(t, h, "pi-setup", "pi-setup")
	keys := len(c.Config().ClientKeys)
	if code, _, body := connectWith(t, h, "pi", `{"agent_tools":false}`); code != http.StatusOK {
		t.Fatalf("connect = %d %s", code, body)
	}
	sub := c.Events().Subscribe([]string{management.EventClientChanged}, "")
	defer sub.Close()
	logs := captureLog(t)
	writeTestFile(t, migrate, "")
	moved := make(chan error, 1)
	other := make(chan int, 1)
	defer runtime.GOMAXPROCS(runtime.GOMAXPROCS(1))
	c.setup.toolsMu.Lock()
	go func() { moved <- c.movePiNames(t.Context()) }()
	time.Sleep(5 * time.Millisecond)
	c.setup.toolsMu.Unlock()
	c.setup.toolsMu.Lock()
	time.Sleep(5 * time.Millisecond)
	go func() {
		other <- manageCall(t, h, http.MethodPost, "/setup/clients/codex/disconnect", "").Code
	}()
	time.Sleep(5 * time.Millisecond)
	c.setup.toolsMu.Unlock()
	waitUntil(t, "Pi to report its old connection", func() bool {
		_, err := os.Stat(migrate + ".preview")
		return err == nil
	})
	if err := os.Rename(migrate+".preview", migrate+".warning"); err != nil {
		t.Fatal(err)
	}
	code, off, body := connectCall(t, h, "disconnect", "pi")
	if err := <-moved; err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(migrate + ".warning"); !os.IsNotExist(err) {
		t.Fatal("the add-on did not return a migration warning")
	}
	if got := logs.String(); !strings.Contains(got, "old Pi plugin") || strings.Contains(got, "sensitive cleanup detail") {
		t.Errorf("wanted a safe Pi cleanup warning after migration, got %q", got)
	}
	if got := <-other; got != http.StatusConflict {
		t.Errorf("disconnecting an unconnected Codex = %d, want 409", got)
	}
	if code != http.StatusOK || !off.KeyRemoved {
		t.Fatalf("disconnect = %d %s", code, body)
	}
	if got := nextClientChanged(t, sub, "migration"); got.ID != "pi" || !got.ConnectedByPluxy {
		t.Errorf("migration event = %+v", got)
	}
	if got := nextClientChanged(t, sub, "disconnect"); got.ID != "pi" || got.ConnectedByPluxy {
		t.Errorf("disconnect event = %+v", got)
	}
	if c.setup.hasRecord("pi") || len(c.Config().ClientKeys) != keys {
		t.Errorf("after disconnect: Pi recorded = %v, client keys = %d, want %d", c.setup.hasRecord("pi"), len(c.Config().ClientKeys), keys)
	}
	if _, err := os.Stat(filepath.Join(home, ".pi", "agent", "pluxy.json")); !os.IsNotExist(err) {
		t.Errorf("Pi config after disconnect: %v", err)
	}
}
