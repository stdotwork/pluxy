package core

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/stdotwork/pluxy/management"
)

var everyToolCrate = []string{"opencode", "pi-setup", "omp-setup", "claude-desktop", "grok-setup", "hermes-setup", "gemini-setup", "aider-setup", "crush-setup", "kilo-setup"}

func asAnEarlierPluxyWroteIt(t *testing.T, c *Core, id string, change func(input map[string]any)) {
	t.Helper()
	ctx := context.Background()
	c.setup.toolsMu.Lock()
	defer c.setup.toolsMu.Unlock()
	rec, err := c.setup.record(id)
	if err != nil || rec == nil {
		t.Fatalf("%s has no record: %v", id, err)
	}
	prog, err := c.clientTool(ctx, id, id, userHomeDir(), false)
	if err != nil {
		t.Fatal(err)
	}
	p, err := previewTool(ctx, prog, map[string]any{"base_url": connectURL})
	if err != nil {
		t.Fatal(err)
	}
	input, _, _, err := c.connectInput(ctx, prog, id, "", p, rec)
	if err != nil {
		t.Fatal(err)
	}
	change(input)
	input["targets"], input["base_url"] = p.Targets, connectURL
	if _, err := callTool(ctx, prog, "apply", input, map[string]string{"key": c.recordedKey(rec)}); err != nil {
		t.Fatal(err)
	}
	rec.Build, rec.Update = "", nil
	if err := c.setup.saveRecord(id, rec); err != nil {
		t.Fatal(err)
	}
	for _, target := range p.Targets {
		quietFor(t, target.Target)
	}
}

func quietFor(t *testing.T, path string) {
	t.Helper()
	before := time.Now().Add(-time.Minute)
	if err := os.Chtimes(path, before, before); err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
}

func updateCall(t *testing.T, h http.Handler, tool, path, body string) (int, management.ClientConnection, string) {
	t.Helper()
	rec := manageCall(t, h, http.MethodPost, "/setup/clients/"+tool+"/update"+path, body)
	var reply management.ClientConnection
	if rec.Code == http.StatusOK {
		if err := json.Unmarshal(rec.Body.Bytes(), &reply); err != nil {
			t.Fatal(err)
		}
	}
	return rec.Code, reply, rec.Body.String()
}

func updateShown(c *Core, id string) *management.ClientUpdate {
	rec, _ := c.setup.record(id)
	return c.setup.updateOf(id, rec)
}

func TestAToolConnectedByThisPluxyNeedsNoUpdate(t *testing.T) {
	connectHome(t)
	c, h := startConnectCore(t, servingCore)
	installClientTools(t, h, everyToolCrate...)
	for _, id := range connectableTools() {
		t.Run(id, func(t *testing.T) {
			if code, _, body := connectCall(t, h, "connect", id); code != http.StatusOK {
				t.Fatalf("connect = %d %s", code, body)
			}
			asAnEarlierPluxyWroteIt(t, c, id, func(map[string]any) {})
			rec, err := c.setup.record(id)
			if err != nil {
				t.Fatal(err)
			}
			client := management.SetupClient{ID: id, Name: id}
			plan, _, err := c.planToolUpdate(context.Background(), client, rec, writtenJustNow)
			if err != nil || plan == nil {
				t.Fatalf("no plan: %v", err)
			}
			if !plan.Known || plan.Due || len(plan.Files) != 0 {
				t.Errorf("the plan right after a connect = %+v", plan)
			}
			if !c.bringToolUpToDate(context.Background(), id) || updateShown(c, id) != nil {
				t.Errorf("an update shows: %+v", updateShown(c, id))
			}
			if rec, _ := c.setup.record(id); rec.Build != c.toolBuild(id) {
				t.Errorf("the record names build %q", rec.Build)
			}
		})
	}
}

func TestClaudeCodeIsBroughtUpToDateByItselfAndUndoPutsItBack(t *testing.T) {
	home := connectHome(t)
	config := filepath.Join(t.TempDir(), "config.json")
	writeTestFile(t, config, servingCore)
	c, err := Start(Options{ConfigPath: config, SafeMode: true, Program: agentProgram})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(c.Stop)
	h := c.Management()
	installClientTools(t, h)
	settings := filepath.Join(home, ".claude", "settings.json")
	original := "{\n  \"theme\": \"dark\"\n}\n"
	writeTestFile(t, settings, original)
	if code, _, body := connectWith(t, h, "claude-code", `{"agent_tools": true}`); code != http.StatusOK {
		t.Fatalf("connect = %d %s", code, body)
	}
	asAnEarlierPluxyWroteIt(t, c, "claude-code", func(input map[string]any) {
		input["max_context_tokens"], input["picker"] = 200_000, []map[string]any{}
	})
	earlier := readFileOr(settings)
	keys := len(clientKeys(t, h))

	if !c.bringToolUpToDate(context.Background(), "claude-code") {
		t.Fatal("the update waits")
	}
	updated := readFileOr(settings)
	if !strings.Contains(updated, `"CLAUDE_CODE_MAX_CONTEXT_TOKENS": "1000000"`) || !strings.Contains(updated, "fake-gpt-1") || !strings.Contains(updated, `"theme": "dark"`) || !strings.Contains(updated, "mcp__pluxy") {
		t.Fatalf("after the update:\n%s", updated)
	}
	if got := len(clientKeys(t, h)); got != keys {
		t.Errorf("%d client keys, had %d", got, keys)
	}
	u := updateShown(c, "claude-code")
	if u == nil || u.State != management.ClientUpdateApplied || !slices.ContainsFunc(u.Changes, func(ch management.ClientUpdateChange) bool {
		return ch == management.ClientUpdateChange{File: displayPath("~/.claude/settings.json"), Setting: "env.CLAUDE_CODE_MAX_CONTEXT_TOKENS", Change: management.ClientSettingChanged, From: "200000", To: "1000000"}
	}) {
		t.Errorf("the update shown = %+v", u)
	}
	if u == nil || u.Seen || !slices.Contains(u.Summary, management.ClientUpdateLine{Text: "Conversation length before it is compacted: 200,000 tokens → 1,000,000 tokens"}) {
		t.Errorf("an update made by itself starts as %+v", u)
	}
	if code, reply, body := updateCall(t, h, "claude-code", "/seen", ""); code != http.StatusOK || reply.Client.Update == nil || !reply.Client.Update.Seen {
		t.Errorf("seen = %d %s", code, body)
	}

	code, reply, body := updateCall(t, h, "claude-code", "/undo", "")
	if code != http.StatusOK || reply.Client.Update != nil || reply.Client.AgentTools != management.AgentToolsOn {
		t.Fatalf("undo = %d %s", code, body)
	}
	if got := readFileOr(settings); got != earlier {
		t.Errorf("after undo:\n%s\nwant:\n%s", got, earlier)
	}
	quietFor(t, settings)
	if !c.bringToolUpToDate(context.Background(), "claude-code") || readFileOr(settings) != earlier {
		t.Error("the undone update came back by itself")
	}
	if code, _, body := updateCall(t, h, "claude-code", "/undo", ""); code != http.StatusConflict {
		t.Errorf("a second undo = %d %s", code, body)
	}
	if code, _, body := updateCall(t, h, "claude-code", "/seen", ""); code != http.StatusConflict {
		t.Errorf("seen after undo = %d %s", code, body)
	}
	rec, err := c.setup.record("claude-code")
	if err != nil {
		t.Fatal(err)
	}
	rec.Build = "an earlier pluxy"
	if err := c.setup.saveRecord("claude-code", rec); err != nil {
		t.Fatal(err)
	}
	if !c.bringToolUpToDate(context.Background(), "claude-code") || readFileOr(settings) != earlier {
		t.Error("the next pluxy made the undone update again by itself")
	}
	if u := updateShown(c, "claude-code"); u == nil || u.State != management.ClientUpdateOffered {
		t.Errorf("the next pluxy shows %+v, want an offer", u)
	}
	if code, _, body := connectCall(t, h, "disconnect", "claude-code"); code != http.StatusOK || readFileOr(settings) != original {
		t.Errorf("disconnect = %d %s, file:\n%s", code, body, readFileOr(settings))
	}
}

func TestDisconnectAfterAnUpdatePutsTheFirstFileBack(t *testing.T) {
	home := connectHome(t)
	c, h := startConnectCore(t, servingCore)
	installClientTools(t, h)
	settings := filepath.Join(home, ".claude", "settings.json")
	original := "{\n  \"theme\": \"dark\"\n}\n"
	writeTestFile(t, settings, original)
	connectCall(t, h, "connect", "claude-code")
	asAnEarlierPluxyWroteIt(t, c, "claude-code", func(input map[string]any) { input["picker"] = []map[string]any{} })
	c.bringToolUpToDate(context.Background(), "claude-code")
	if u := updateShown(c, "claude-code"); u == nil || u.State != management.ClientUpdateApplied {
		t.Fatalf("the update shown = %+v", u)
	}
	if code, _, body := connectCall(t, h, "disconnect", "claude-code"); code != http.StatusOK || readFileOr(settings) != original {
		t.Errorf("disconnect = %d %s, file:\n%s", code, body, readFileOr(settings))
	}
}

func TestAToolThePersonEditedGetsAnOfferThatSaysWhatChanges(t *testing.T) {
	home := connectHome(t)
	c, h := startConnectCore(t, servingCore)
	installClientTools(t, h)
	settings := filepath.Join(home, ".claude", "settings.json")
	edit := func() string {
		t.Helper()
		connectCall(t, h, "connect", "claude-code")
		asAnEarlierPluxyWroteIt(t, c, "claude-code", func(input map[string]any) {
			input["max_context_tokens"], input["picker"] = 200_000, []map[string]any{}
		})
		edited := strings.Replace(readFileOr(settings), `"CLAUDE_CODE_ENABLE_GATEWAY_MODEL_DISCOVERY": "1"`, `"CLAUDE_CODE_ENABLE_GATEWAY_MODEL_DISCOVERY": "0"`, 1)
		writeTestFile(t, settings, edited)
		quietFor(t, settings)
		if !c.bringToolUpToDate(context.Background(), "claude-code") || readFileOr(settings) != edited {
			t.Fatalf("an edited file was changed:\n%s", readFileOr(settings))
		}
		return edited
	}
	edited := edit()
	u := updateShown(c, "claude-code")
	if u == nil || u.State != management.ClientUpdateOffered || u.Plan == "" || !u.Changes[0].Edited || u.Changes[0].Setting != "env.CLAUDE_CODE_ENABLE_GATEWAY_MODEL_DISCOVERY" || u.Changes[0].From != "0" {
		t.Fatalf("the offer = %+v", u)
	}
	if notices := c.offeredUpdates(); len(notices) != 1 || !strings.Contains(notices[0], "pluxy tool update claude-code") {
		t.Errorf("notices = %q", notices)
	}

	writeTestFile(t, settings, strings.Replace(edited, `"0"`, `"false"`, 1))
	if code, _, body := updateCall(t, h, "claude-code", "", `{"plan":"`+u.Plan+`"}`); code != http.StatusConflict || !strings.Contains(readFileOr(settings), `"false"`) {
		t.Errorf("an update other than the one shown = %d %s", code, body)
	}
	u = updateShown(c, "claude-code")
	if u == nil || u.Changes[0].From != "false" {
		t.Fatalf("the offer after another edit = %+v", u)
	}
	edited = readFileOr(settings)
	if code, reply, body := updateCall(t, h, "claude-code", "", `{"plan":"`+u.Plan+`"}`); code != http.StatusOK || reply.Client.Update == nil || reply.Client.Update.State != management.ClientUpdateApplied || !reply.Client.Update.Seen {
		t.Fatalf("update = %d %s", code, body)
	}
	if got := readFileOr(settings); !strings.Contains(got, `"CLAUDE_CODE_ENABLE_GATEWAY_MODEL_DISCOVERY": "1"`) || !strings.Contains(got, `"1000000"`) {
		t.Errorf("after the update:\n%s", got)
	}
	if code, _, body := updateCall(t, h, "claude-code", "/undo", ""); code != http.StatusOK || readFileOr(settings) != edited {
		t.Errorf("undo = %d %s, file:\n%s", code, body, readFileOr(settings))
	}

	connectCall(t, h, "disconnect", "claude-code")
	edited = edit()
	if code, reply, body := updateCall(t, h, "claude-code", "/keep", ""); code != http.StatusOK || reply.Client.Update != nil {
		t.Errorf("keep = %d %s", code, body)
	}
	if !c.bringToolUpToDate(context.Background(), "claude-code") || updateShown(c, "claude-code") != nil || readFileOr(settings) != edited {
		t.Error("kept settings are offered again by the same pluxy")
	}
}

func TestFailedRenewalSave(t *testing.T) {
	t.Run("keeps the earlier connection due", func(t *testing.T) { failRenewalSave(t, false, false) })
	t.Run("reports a failed restore", func(t *testing.T) { failRenewalSave(t, true, false) })
	t.Run("reports a failed restore after the plan changed", func(t *testing.T) { failRenewalSave(t, true, true) })
}

func failRenewalSave(t *testing.T, failRestore, stale bool) {
	const id = "claude-code"
	home := connectHome(t)
	c, h := startConnectCore(t, servingCore)
	installClientTools(t, h)
	if code, _, body := connectWith(t, h, id, `{"agent_tools":false}`); code != http.StatusOK {
		t.Fatalf("connect = %d %s", code, body)
	}
	asAnEarlierPluxyWroteIt(t, c, id, func(input map[string]any) { input["picker"] = []map[string]any{} })
	settings := filepath.Join(home, ".claude", "settings.json")
	path := filepath.Join(c.setup.toolsDir().Path, id+".json")
	earlier, record := readFileOr(settings), readFileOr(path)
	rec, err := c.setup.record(id)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	plan, _, err := c.planToolUpdate(ctx, management.SetupClient{ID: id, Name: "Claude Code"}, rec, neverWait)
	if err != nil || plan == nil || !plan.Safe || !plan.Due {
		t.Fatalf("want a safe update: %v, %v", plan, err)
	}
	offer := plan.update(home)
	if stale {
		offer.plan = "obsolete"
	}
	c.offerUpdate(ctx, id, offer)
	onRecord := c.setup.onRecord
	writes := 0
	c.setup.onRecord = func() {
		writes++
		switch writes {
		case 1:
			if err := os.Rename(path, path+".saved"); err != nil {
				t.Fatal(err)
			}
			if err := os.Mkdir(path, 0o700); err != nil {
				t.Fatal(err)
			}
		case 2:
			if failRestore {
				return
			}
			if err := os.Remove(path); err != nil {
				t.Fatal(err)
			}
			if err := os.Rename(path+".saved", path); err != nil {
				t.Fatal(err)
			}
		}
	}
	response := manageCall(t, h, http.MethodPost, "/setup/clients/"+id+"/update", `{"plan":"`+offer.plan+`"}`)
	c.setup.onRecord = onRecord
	code, body := response.Code, response.Body.String()
	if stale && (code != http.StatusConflict || errorCodeOf(t, response) != "conflict" || !strings.Contains(body, errPlanChanged.msg)) {
		t.Errorf("lost the plan conflict: %d %s", code, body)
	}
	if writes < 2 || code == http.StatusOK || readFileOr(settings) != earlier {
		t.Fatalf("want a failed renewal save before apply, got %d writes and %d %s", writes, code, body)
	}
	if failRestore {
		if !strings.Contains(body, "could not restore the previous connection record") || strings.Contains(body, id+".json") {
			t.Errorf("want a recovery warning without the local path: %d %s", code, body)
		}
		return
	}
	if readFileOr(path) != record {
		t.Error("the failed renewal replaced the earlier connection record")
	}
	c.setup.forgetOffer(id)
	if !c.bringToolUpToDate(ctx, id) || readFileOr(settings) == earlier {
		t.Error("the next update check skipped the failed renewal")
	}
}

func TestConnectionRestoreError(t *testing.T) {
	restore := errors.New("private restore details")
	refused := &editError{http.StatusUnprocessableEntity, "refused", "private refusal details"}
	if got := connectionFailure("Claude Code", refused, nil); got != refused {
		t.Fatalf("ordinary refusal changed: %v", got)
	}
	for _, cause := range []*editError{errPlanChanged, refused} {
		err := connectionFailure("Claude Code", cause, restore)
		var public *editError
		if !errors.Is(err, cause) || !errors.Is(err, restore) || !errors.As(err, &public) {
			t.Fatalf("lost cause or restore error: %v", err)
		}
		if public.status != cause.status || public.code != cause.code || public.msg != err.Error() ||
			!strings.Contains(public.msg, "could not restore") || strings.Contains(public.msg, "private") {
			t.Errorf("unexpected recovery error: %+v", public)
		}
	}
}

func TestAnUpdateWaitsWhileTheFileIsBeingWrittenOrModelsAreMissing(t *testing.T) {
	home := connectHome(t)
	c, h := startConnectCore(t, servingCore)
	installClientTools(t, h)
	settings := filepath.Join(home, ".claude", "settings.json")
	connectCall(t, h, "connect", "claude-code")
	asAnEarlierPluxyWroteIt(t, c, "claude-code", func(input map[string]any) { input["picker"] = []map[string]any{} })
	earlier := readFileOr(settings)
	writeTestFile(t, settings, earlier)
	if c.bringToolUpToDate(context.Background(), "claude-code") || readFileOr(settings) != earlier {
		t.Error("a file written a moment ago was changed")
	}
	quietFor(t, settings)
	if !c.bringToolUpToDate(context.Background(), "claude-code") || readFileOr(settings) == earlier {
		t.Error("the update did not follow once the file was quiet")
	}
}

func TestAToolPointedElsewhereIsLeftAlone(t *testing.T) {
	home := connectHome(t)
	c, h := startConnectCore(t, servingCore)
	installClientTools(t, h)
	settings := filepath.Join(home, ".claude", "settings.json")
	connectCall(t, h, "connect", "claude-code")
	asAnEarlierPluxyWroteIt(t, c, "claude-code", func(input map[string]any) { input["picker"] = []map[string]any{} })
	moved := strings.Replace(readFileOr(settings), connectURL, "https://elsewhere.example", 1)
	writeTestFile(t, settings, moved)
	quietFor(t, settings)
	if !c.bringToolUpToDate(context.Background(), "claude-code") || updateShown(c, "claude-code") != nil || readFileOr(settings) != moved {
		t.Errorf("offer %+v, file:\n%s", updateShown(c, "claude-code"), readFileOr(settings))
	}
}

func TestOtherToolsAreBroughtUpToDateAndUndone(t *testing.T) {
	connectHome(t)
	c, h := startConnectCore(t, servingCore)
	installClientTools(t, h, "opencode", "kilo-setup")
	firstOnly := func(input map[string]any) {
		switch models := input["models"].(type) {
		case []map[string]any:
			input["models"] = models[:1]
		case []any:
			input["models"] = models[:1]
		}
	}
	for _, id := range []string{"codex", "opencode", "kilo"} {
		t.Run(id, func(t *testing.T) {
			if code, _, body := connectCall(t, h, "connect", id); code != http.StatusOK {
				t.Fatalf("connect = %d %s", code, body)
			}
			connected := toolFiles(t, c, id)
			asAnEarlierPluxyWroteIt(t, c, id, firstOnly)
			earlier := toolFiles(t, c, id)
			if slices.Equal(connected, earlier) {
				t.Fatal("the earlier recipe wrote the same files")
			}
			for _, f := range toolPaths(t, c, id) {
				quietFor(t, f)
			}
			c.bringToolUpToDate(context.Background(), id)
			if u := updateShown(c, id); u == nil || u.State != management.ClientUpdateApplied {
				t.Fatalf("the update shown = %+v", u)
			}
			if code, _, body := updateCall(t, h, id, "/undo", ""); code != http.StatusOK || !slices.Equal(toolFiles(t, c, id), earlier) {
				t.Errorf("undo = %d %s, files:\n%s\nwant:\n%s", code, body, strings.Join(toolFiles(t, c, id), "\n"), strings.Join(earlier, "\n"))
			}
		})
	}
}

func toolPaths(t *testing.T, c *Core, id string) []string {
	t.Helper()
	prog, err := c.clientTool(context.Background(), id, id, userHomeDir(), false)
	if err != nil {
		t.Fatal(err)
	}
	p, err := previewTool(context.Background(), prog, map[string]any{})
	if err != nil {
		t.Fatal(err)
	}
	var paths []string
	for _, target := range p.Targets {
		paths = append(paths, target.Target)
	}
	return paths
}

func toolFiles(t *testing.T, c *Core, id string) []string {
	t.Helper()
	var out []string
	for _, p := range toolPaths(t, c, id) {
		out = append(out, readFileOr(p))
	}
	return out
}

func TestConnectingPiAgainBringsItsPluginUpToDate(t *testing.T) {
	home := connectHome(t)
	_, h := startConnectCore(t, servingCore)
	installClientTools(t, h, "pi-setup")
	if code, _, body := connectCall(t, h, "connect", "pi"); code != http.StatusOK {
		t.Fatalf("connect = %d %s", code, body)
	}
	marker := filepath.Join(home, ".pi", "agent", piAdapterFolder, ".pluxy-adapter.json")
	now := readFileOr(marker)
	version, _ := readJSONFile(t, marker)["version"].(string)
	writeTestFile(t, marker, strings.Replace(now, version, "1.0.0-pluxy.1", 1))
	if code, _, body := connectCall(t, h, "connect", "pi"); code != http.StatusOK || readFileOr(marker) != now {
		t.Errorf("connect again = %d %s, plugin:\n%s", code, body, readFileOr(marker))
	}
}

func TestAnApprovedUpdateWaitsForTheToolToFinishWriting(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings.json")
	targets := []toolTarget{{Target: path}}
	writeTestFile(t, path, "{")
	var finished time.Time
	done := make(chan struct{})
	go func() {
		defer close(done)
		for range 4 {
			time.Sleep(toolPause / 2)
			if err := os.WriteFile(path, []byte("{}"), 0o600); err != nil {
				t.Error(err)
			}
			finished = time.Now()
		}
	}()
	if err := waitForPause(context.Background(), "Claude Code", targets); err != nil {
		t.Fatal(err)
	}
	<-done
	if quiet := time.Since(finished); quiet < toolPause-50*time.Millisecond {
		t.Errorf("went on %s after the tool's last write, want %s", quiet, toolPause)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	writeTestFile(t, path, "{")
	if err := waitForPause(ctx, "Claude Code", targets); err == nil || !strings.Contains(err.Error(), "Claude Code is writing its settings right now") {
		t.Errorf("a file that keeps changing: %v", err)
	}
}
