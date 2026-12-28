package host

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stdotwork/pluxy/internal/testenv"
	"github.com/stdotwork/pluxy/internal/toolenv"
)

const fakeAppToolSrc = `package main

import (
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

var writeMu sync.Mutex

func writeFrame(v any) error {
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	var head [4]byte
	binary.BigEndian.PutUint32(head[:], uint32(len(b)))
	writeMu.Lock()
	defer writeMu.Unlock()
	if _, err := os.Stdout.Write(head[:]); err != nil {
		return err
	}
	_, err = os.Stdout.Write(b)
	return err
}

func readFrame() (map[string]json.RawMessage, error) {
	var head [4]byte
	if _, err := io.ReadFull(os.Stdin, head[:]); err != nil {
		return nil, err
	}
	n := binary.BigEndian.Uint32(head[:])
	body := make([]byte, n)
	if _, err := io.ReadFull(os.Stdin, body); err != nil {
		return nil, err
	}
	var m map[string]json.RawMessage
	if err := json.Unmarshal(body, &m); err != nil {
		return nil, err
	}
	return m, nil
}

func str(m map[string]json.RawMessage, k string) string {
	var s string
	_ = json.Unmarshal(m[k], &s)
	return s
}

func modeOf(dir string) string {
	b, err := os.ReadFile(filepath.Join(dir, "mode"))
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(b))
}

type waiter struct {
	mu      sync.Mutex
	pending map[string]chan map[string]json.RawMessage
	seq     int
}

func (w *waiter) ask(frame map[string]any) map[string]json.RawMessage {
	w.mu.Lock()
	w.seq++
	id := fmt.Sprintf("r-%d", w.seq)
	ch := make(chan map[string]json.RawMessage, 1)
	w.pending[id] = ch
	w.mu.Unlock()
	frame["id"] = id
	_ = writeFrame(frame)
	return <-ch
}

func (w *waiter) askWithID(id string, frame map[string]any) map[string]json.RawMessage {
	w.mu.Lock()
	ch := make(chan map[string]json.RawMessage, 1)
	w.pending[id] = ch
	w.mu.Unlock()
	frame["id"] = id
	_ = writeFrame(frame)
	return <-ch
}

func (w *waiter) deliver(id string, frame map[string]json.RawMessage) bool {
	w.mu.Lock()
	ch := w.pending[id]
	delete(w.pending, id)
	w.mu.Unlock()
	if ch == nil {
		return false
	}
	ch <- frame
	return true
}

func main() {
	id := os.Getenv("PLUXY_EXTENSION_ID")
	sha := os.Getenv("PLUXY_APP_ARTIFACT_SHA256")
	dataDir := os.Getenv("PLUXY_TOOL_DATA_DIR")
	mode := modeOf(dataDir)

	versions := []any{0}
	switch mode {
	case "hello-not-hello":
		_ = writeFrame(map[string]any{"type": "result", "id": "c-1"})
		time.Sleep(time.Second)
		return
	case "hello-bad-contract":
		_ = writeFrame(map[string]any{"type": "hello", "contract": "other", "versions": []int{0}, "id": id, "sha256": sha})
		time.Sleep(time.Second)
		return
	case "hello-bad-version":
		_ = writeFrame(map[string]any{"type": "hello", "contract": "app", "versions": []int{1}, "id": id, "sha256": sha})
		time.Sleep(time.Second)
		return
	case "hello-null-version":
		versions = []any{nil}
	case "hello-bad-id":
		_ = writeFrame(map[string]any{"type": "hello", "contract": "app", "versions": []int{0}, "id": "other/id", "sha256": sha})
		time.Sleep(time.Second)
		return
	case "hello-bad-sha":
		_ = writeFrame(map[string]any{"type": "hello", "contract": "app", "versions": []int{0}, "id": id, "sha256": "deadbeef"})
		time.Sleep(time.Second)
		return
	case "hello-timeout":
		time.Sleep(5 * time.Second)
		return
	}

	_ = writeFrame(map[string]any{
		"type":     "hello",
		"contract": "app",
		"versions": versions,
		"id":       id,
		"sha256":   sha,
	})

	var manifest struct {
		App struct {
			Operations []struct {
				ID          string ` + "`json:\"id\"`" + `
				Description string ` + "`json:\"description\"`" + `
			} ` + "`json:\"operations\"`" + `
			State struct {
				Version int ` + "`json:\"version\"`" + `
			} ` + "`json:\"state\"`" + `
		} ` + "`json:\"app\"`" + `
	}
	if mb, err := os.ReadFile("pluxy-extension.json"); err == nil {
		_ = json.Unmarshal(mb, &manifest)
	}

	w := &waiter{pending: map[string]chan map[string]json.RawMessage{}}
	cancels := map[string]chan struct{}{}
	var cancelMu sync.Mutex
	var lastUnknown json.RawMessage
	var lastJournals json.RawMessage
	var describeChecks map[string]any

	for {
		frame, err := readFrame()
		if err != nil {
			return
		}
		typ := str(frame, "type")
		fid := str(frame, "id")
		switch typ {
		case "result", "error":
			w.deliver(fid, frame)
		case "cancel":
			cancelMu.Lock()
			ch := cancels[fid]
			cancelMu.Unlock()
			if ch != nil {
				select {
				case <-ch:
				default:
					close(ch)
				}
			}
		case "call":
			op := str(frame, "op")
			cancelCh := make(chan struct{})
			cancelMu.Lock()
			cancels[fid] = cancelCh
			cancelMu.Unlock()
			go func(callID, op string, frame map[string]json.RawMessage, cancelCh chan struct{}) {
				if op == "describe" {
					lastUnknown = frame["unknown"]
					lastJournals = frame["journals"]
					switch mode {
					case "describe-bad-ops":
						_ = writeFrame(map[string]any{
							"type":       "result",
							"id":         callID,
							"operations": []map[string]any{{"id": "only-one", "description": "x"}},
							"state":      map[string]any{"version": manifest.App.State.Version},
						})
						return
					case "describe-bad-state":
						_ = writeFrame(map[string]any{
							"type":       "result",
							"id":         callID,
							"operations": manifest.App.Operations,
							"state":      map[string]any{"version": manifest.App.State.Version + 99},
						})
						return
					case "describe-error":
						_ = writeFrame(map[string]any{
							"type":  "error",
							"id":    callID,
							"error": map[string]any{"code": "internal", "message": "cannot describe"},
						})
						return
					case "describe-no-reconcile":
						_ = writeFrame(map[string]any{
							"type":       "result",
							"id":         callID,
							"operations": manifest.App.Operations,
							"state":      map[string]any{"version": manifest.App.State.Version},
						})
						return
					}
					var journals []map[string]any
					_ = json.Unmarshal(frame["journals"], &journals)
					if len(journals) > 0 {
						describeChecks = map[string]any{}
						describeChecks["put_refused"] = w.ask(map[string]any{"type": "vault", "for": callID, "op": "backup.put", "label": "x", "data": ""})
						describeChecks["delete_refused"] = w.ask(map[string]any{"type": "vault", "for": callID, "op": "backup.delete", "backup": "b-00000000000000000000000000000000"})
						describeChecks["begin_refused"] = w.ask(map[string]any{"type": "vault", "for": callID, "op": "journal.begin", "intent": map[string]any{}})
						describeChecks["other_end_refused"] = w.ask(map[string]any{"type": "vault", "for": callID, "op": "journal.end", "journal": "j-00000000000000000000000000000000", "outcome": "rolled_back"})
						describeChecks["list_ok"] = w.ask(map[string]any{"type": "vault", "for": callID, "op": "backup.list"})
						for _, j := range journals {
							jid, _ := j["id"].(string)
							describeChecks["end_ok"] = w.ask(map[string]any{"type": "vault", "for": callID, "op": "journal.end", "journal": jid, "outcome": "rolled_back"})
						}
					}
					_ = writeFrame(map[string]any{
						"type":       "result",
						"id":         callID,
						"operations": manifest.App.Operations,
						"state":      map[string]any{"version": manifest.App.State.Version},
					})
					if mode == "stop-reading" {
						_ = os.WriteFile(filepath.Join(dataDir, "started"), nil, 0o600)
					}
					return
				}

				switch op {
				case "echo":
					fmt.Fprintf(os.Stderr, "hello from stderr\nsecond line\n")
					var in any
					_ = json.Unmarshal(frame["input"], &in)
					_ = writeFrame(map[string]any{
						"type": "result",
						"id":   callID,
						"output": map[string]any{
							"input":           in,
							"env":             os.Environ(),
							"unknown":         json.RawMessage(lastUnknown),
							"journals":        json.RawMessage(lastJournals),
							"describe_checks": describeChecks,
						},
					})
				case "secret-leak":
					var in map[string]any
					_ = json.Unmarshal(frame["input"], &in)
					var secs map[string]string
					_ = json.Unmarshal(frame["secrets"], &secs)
					ref, _ := in["key"].(string)
					val := secs[ref]
					fmt.Fprintf(os.Stderr, "stderr secret %s ref %s\n", val, ref)
					_ = writeFrame(map[string]any{
						"type": "result",
						"id":   callID,
						"output": map[string]any{
							"ref_len":   len(ref),
							"ref_start": strings.HasPrefix(ref, "r-"),
							"val_len":   len(val),
							"leaked":    "prefix " + val + " suffix",
							val:         "secret-key",
						},
					})
				case "secret-vault-leak":
					var in map[string]any
					_ = json.Unmarshal(frame["input"], &in)
					var secs map[string]string
					_ = json.Unmarshal(frame["secrets"], &secs)
					ref, _ := in["key"].(string)
					val := secs[ref]
					r1 := w.ask(map[string]any{"type": "vault", "for": callID, "op": "backup.put", "label": "has " + val, "data": ""})
					r2 := w.ask(map[string]any{"type": "vault", "for": callID, "op": "backup.put", "label": "has " + ref, "data": ""})
					r3 := w.ask(map[string]any{"type": "vault", "for": callID, "op": "journal.begin", "intent": map[string]any{"k": val}})
					r4 := w.ask(map[string]any{"type": "vault", "for": callID, "op": "journal.begin", "intent": map[string]any{"k": ref}})
					_ = writeFrame(map[string]any{
						"type":   "result",
						"id":     callID,
						"output": map[string]any{"label_val": r1, "label_ref": r2, "intent_val": r3, "intent_ref": r4},
					})
				case "op-error":
					var in map[string]any
					_ = json.Unmarshal(frame["input"], &in)
					var secs map[string]string
					_ = json.Unmarshal(frame["secrets"], &secs)
					ref, _ := in["key"].(string)
					val := secs[ref]
					_ = writeFrame(map[string]any{
						"type":  "error",
						"id":    callID,
						"error": map[string]any{"code": "invalid_request", "message": "failed with " + val},
					})
				case "oversize-frame":
					big := strings.Repeat("a", (1<<20)+16)
					_ = writeFrame(map[string]any{"type": "result", "id": callID, "output": big})
				case "missing-id":
					_ = writeFrame(map[string]any{"type": "progress", "value": 1})
				case "unknown-type":
					_ = writeFrame(map[string]any{"type": "mystery", "id": "m-1"})
				case "invalid-json":
					var head [4]byte
					body := []byte("{not json")
					binary.BigEndian.PutUint32(head[:], uint32(len(body)))
					writeMu.Lock()
					_, _ = os.Stdout.Write(head[:])
					_, _ = os.Stdout.Write(body)
					writeMu.Unlock()
				case "host-requests":
					_ = writeFrame(map[string]any{"type": "progress", "id": callID, "value": map[string]any{"pct": 50}})
					_ = writeFrame(map[string]any{"type": "cancel", "id": "nonexistent-subreq"})
					replies := map[string]any{}
					for _, kind := range []string{"call", "jobs", "spawn", "runtime", "files"} {
						replies[kind] = w.ask(map[string]any{"type": kind, "for": callID, "op": "x", "package": "a/b", "input": map[string]any{}})
					}
					for _, f := range []string{"chain", "caller", "requester", "from", "origin", "context"} {
						req := map[string]any{"type": "vault", "for": callID, "op": "backup.list"}
						req[f] = "forged"
						replies["id_"+f] = w.ask(req)
					}
					replies["bad_for"] = w.ask(map[string]any{"type": "vault", "for": "c-999", "op": "backup.list"})
					replies["bad_ticket"] = w.askWithID("bad id!", map[string]any{"type": "vault", "for": callID, "op": "backup.list"})
					_ = writeFrame(map[string]any{"type": "result", "id": callID, "output": replies})
				case "cancel-coop":
					_ = os.WriteFile(filepath.Join(dataDir, "started"), nil, 0o600)
					<-cancelCh
					_ = writeFrame(map[string]any{
						"type":  "error",
						"id":    callID,
						"error": map[string]any{"code": "cancelled", "message": "stopped cleanly"},
					})
				case "cancel-hang":
					_ = os.WriteFile(filepath.Join(dataDir, "started"), nil, 0o600)
					select {}
				case "crash-write", "crash-read":
					os.Exit(2)
				case "crash-with-journal":
					_ = w.ask(map[string]any{"type": "vault", "for": callID, "op": "backup.put", "label": "before-crash", "data": base64.StdEncoding.EncodeToString([]byte("orig"))})
					_ = w.ask(map[string]any{"type": "vault", "for": callID, "op": "journal.begin", "intent": map[string]any{"step": "halfway"}})
					os.Exit(2)
				case "vault-ops":
					var in struct {
						Steps []struct {
							Action string         ` + "`json:\"action\"`" + `
							Req    map[string]any ` + "`json:\"req\"`" + `
						} ` + "`json:\"steps\"`" + `
					}
					_ = json.Unmarshal(frame["input"], &in)
					var results []map[string]json.RawMessage
					var lastJournal string
					for _, step := range in.Steps {
						req := map[string]any{"type": "vault", "for": callID, "op": step.Action}
						for k, v := range step.Req {
							if s, ok := v.(string); ok && s == "$LAST_JOURNAL" {
								req[k] = lastJournal
							} else {
								req[k] = v
							}
						}
						reply := w.ask(req)
						if str(reply, "type") == "result" && step.Action == "journal.begin" {
							var out struct {
								Journal string ` + "`json:\"journal\"`" + `
							}
							_ = json.Unmarshal(reply["output"], &out)
							if out.Journal != "" {
								lastJournal = out.Journal
							}
						}
						results = append(results, reply)
					}
					_ = writeFrame(map[string]any{"type": "result", "id": callID, "output": results})
				case "serialize-check":
					lockFile := filepath.Join(dataDir, "active.lock")
					f, err := os.OpenFile(lockFile, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
					if err != nil {
						_ = writeFrame(map[string]any{
							"type":  "error",
							"id":    callID,
							"error": map[string]any{"code": "internal", "message": "overlap detected"},
						})
						return
					}
					f.Close()
					time.Sleep(120 * time.Millisecond)
					_ = os.Remove(lockFile)
					_ = writeFrame(map[string]any{"type": "result", "id": callID, "output": map[string]any{"ok": true}})
				default:
					_ = writeFrame(map[string]any{
						"type":  "error",
						"id":    callID,
						"error": map[string]any{"code": "unsupported", "message": "unknown op " + op},
					})
				}
			}(fid, op, frame, cancelCh)
			if mode == "stop-reading" && op == "describe" {
				time.Sleep(time.Minute)
				return
			}
		}
	}
}
`

func buildFakeAppTool(t *testing.T, dir string) string {
	t.Helper()
	srcDir := filepath.Join(dir, "fakesrc")
	if err := os.MkdirAll(srcDir, 0o700); err != nil {
		t.Fatal(err)
	}
	srcPath := filepath.Join(srcDir, "main.go")
	if err := os.WriteFile(srcPath, []byte(fakeAppToolSrc), 0o600); err != nil {
		t.Fatal(err)
	}
	binName := "fake-tool"
	if runtime.GOOS == "windows" {
		binName += ".exe"
	}
	binPath := filepath.Join(dir, binName)
	cmd := exec.Command("go", "build", "-o", binPath, srcPath)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("building fake tool: %v\n%s", err, out)
	}
	return binPath
}

func fakeOperations() []AppOperation {
	emptySchema := json.RawMessage(`{"type":"object"}`)
	return []AppOperation{
		{ID: "echo", Description: "echo", Effect: "read", InputSchema: emptySchema, OutputSchema: emptySchema},
		{ID: "secret-leak", Description: "secret leak", Effect: "write", Secrets: map[string]string{"key": "value"}, InputSchema: emptySchema, OutputSchema: emptySchema},
		{ID: "secret-vault-leak", Description: "secret vault leak", Effect: "write", Secrets: map[string]string{"key": "value"}, InputSchema: emptySchema, OutputSchema: emptySchema},
		{ID: "secret-ref", Description: "secret ref", Effect: "write", Secrets: map[string]string{"key": "reference"}, InputSchema: emptySchema, OutputSchema: emptySchema},
		{ID: "op-error", Description: "op error", Effect: "write", Secrets: map[string]string{"key": "value"}, InputSchema: emptySchema, OutputSchema: emptySchema},
		{ID: "oversize-frame", Description: "oversize", Effect: "read", InputSchema: emptySchema, OutputSchema: emptySchema},
		{ID: "missing-id", Description: "missing id", Effect: "read", InputSchema: emptySchema, OutputSchema: emptySchema},
		{ID: "unknown-type", Description: "unknown type", Effect: "read", InputSchema: emptySchema, OutputSchema: emptySchema},
		{ID: "invalid-json", Description: "invalid json", Effect: "read", InputSchema: emptySchema, OutputSchema: emptySchema},
		{ID: "host-requests", Description: "host requests", Effect: "read", InputSchema: emptySchema, OutputSchema: emptySchema},
		{ID: "cancel-coop", Description: "cancel coop", Effect: "read", InputSchema: emptySchema, OutputSchema: emptySchema},
		{ID: "cancel-hang", Description: "cancel hang", Effect: "write", InputSchema: emptySchema, OutputSchema: emptySchema},
		{ID: "crash-write", Description: "crash write", Effect: "write", InputSchema: emptySchema, OutputSchema: emptySchema},
		{ID: "crash-read", Description: "crash read", Effect: "read", InputSchema: emptySchema, OutputSchema: emptySchema},
		{ID: "crash-with-journal", Description: "crash with journal", Effect: "write", InputSchema: emptySchema, OutputSchema: emptySchema},
		{ID: "vault-ops", Description: "vault ops", Effect: "write", InputSchema: emptySchema, OutputSchema: emptySchema},
		{ID: "serialize-check", Description: "serialize", Effect: "write", InputSchema: emptySchema, OutputSchema: emptySchema},
	}
}

func newFakeTool(t *testing.T, binPath, id string) (*AppTool, *bytes.Buffer) {
	t.Helper()
	pkgDir := t.TempDir()
	homeDir := t.TempDir()
	dataDir := t.TempDir()
	app := AppContribution{
		Version:      0,
		Tier:         "native",
		HostVersions: []int{0},
		Programs:     map[string]string{runtime.GOOS + "/" + runtime.GOARCH: filepath.Base(binPath)},
		Operations:   fakeOperations(),
		State:        &AppState{Version: 0, ReadableVersions: []int{0}},
	}
	manifestBytes, err := json.Marshal(map[string]any{
		"manifest_version": 1,
		"id":               id,
		"version":          "0.1.0",
		"app":              app,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(pkgDir, ManifestFile), manifestBytes, 0o600); err != nil {
		t.Fatal(err)
	}
	prog, err := os.ReadFile(binPath)
	if err != nil {
		t.Fatal(err)
	}
	progPath := filepath.Join(pkgDir, filepath.Base(binPath))
	if err := os.WriteFile(progPath, prog, 0o700); err != nil {
		t.Fatal(err)
	}
	progSum := sha256.Sum256(prog)
	var logBuf bytes.Buffer
	tool := &AppTool{
		ID:            id,
		Dir:           pkgDir,
		Program:       progPath,
		ProgramSHA256: hex.EncodeToString(progSum[:]),
		SHA256:        strings.Repeat("a", 64),
		App:           app,
		Home:          homeDir,
		Data:          dataDir,
		Log:           &logBuf,
	}
	return tool, &logBuf
}

func setFakeMode(t *testing.T, tool *AppTool, mode string) {
	t.Helper()
	dir := filepath.Join(tool.Data, "data")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "mode"), []byte(mode), 0o600); err != nil {
		t.Fatal(err)
	}
}

func cancelOnceStarted(t *testing.T, tool *AppTool) context.Context {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	started := filepath.Join(tool.Data, "data", "started")
	go func() {
		tick := time.NewTicker(time.Millisecond)
		defer tick.Stop()
		for {
			if _, err := os.Stat(started); err == nil {
				cancel()
				return
			}
			select {
			case <-ctx.Done():
				return
			case <-tick.C:
			}
		}
	}()
	return ctx
}

func requireAppErrCode(t *testing.T, err error, wantCode string) *AppToolError {
	t.Helper()
	if err == nil {
		t.Fatalf("expected AppToolError %q, got nil", wantCode)
	}
	var ae *AppToolError
	if !errors.As(err, &ae) {
		t.Fatalf("expected *AppToolError, got %T: %v", err, err)
	}
	if ae.Code != wantCode {
		t.Fatalf("got code %q (%s), want %q", ae.Code, ae.Message, wantCode)
	}
	return ae
}

func TestAppToolFrameLimits(t *testing.T) {
	if _, err := readAppFrame(strings.NewReader("\x00\x10\x00\x01"), appToolMaxFrame); err == nil || !strings.Contains(err.Error(), "1 MiB") {
		t.Errorf("oversized reply: %v, want the 1 MiB limit", err)
	}
	if err := (&appSession{}).writeFrame(strings.Repeat("x", 64<<20)); err == nil || !strings.Contains(err.Error(), "64 MiB") {
		t.Errorf("oversized send: %v, want the 64 MiB limit", err)
	}
}

func TestAppTool(t *testing.T) {
	binPath := buildFakeAppTool(t, t.TempDir())

	t.Run("happy_env_and_stderr", func(t *testing.T) {
		t.Setenv("PLUXY_HOST_LEAK_CHECK", "should-not-leak")
		for _, name := range toolenv.Names {
			t.Setenv(name, "")
			os.Unsetenv(name)
		}
		tool, logBuf := newFakeTool(t, binPath, "test/happy")
		out, err := tool.Call(context.Background(), "echo", map[string]any{"hello": "world"}, nil)
		if err != nil {
			t.Fatalf("Call failed: %v", err)
		}
		var got struct {
			Input map[string]any `json:"input"`
			Env   []string       `json:"env"`
		}
		if err := json.Unmarshal(out, &got); err != nil {
			t.Fatalf("unmarshal output: %v", err)
		}
		if got.Input["hello"] != "world" {
			t.Fatalf("input mismatch: %v", got.Input)
		}
		envMap := map[string]string{}
		for _, kv := range got.Env {
			k, v, ok := strings.Cut(kv, "=")
			if ok {
				envMap[strings.ToUpper(k)] = v
			}
		}
		if _, leaked := envMap["PLUXY_HOST_LEAK_CHECK"]; leaked {
			t.Fatalf("host env leaked to program: %v", got.Env)
		}
		wantEnv := map[string]string{
			"PLUXY_APP_CONTRACT_VERSIONS": "0",
			"PLUXY_EXTENSION_ID":          tool.ID,
			"PLUXY_APP_ARTIFACT_SHA256":   tool.SHA256,
			"HOME":                        tool.Home,
			"PLUXY_TOOL_DATA_DIR":         filepath.Join(tool.Data, "data"),
		}
		for k, want := range wantEnv {
			if envMap[k] != want {
				t.Errorf("env %s = %q, want %q", k, envMap[k], want)
			}
		}
		allowed := map[string]bool{
			"PLUXY_APP_CONTRACT_VERSIONS": true,
			"PLUXY_EXTENSION_ID":          true,
			"PLUXY_APP_ARTIFACT_SHA256":   true,
			"HOME":                        true,
			"PLUXY_TOOL_DATA_DIR":         true,
		}
		if runtime.GOOS == "windows" {
			allowed["SYSTEMROOT"] = true
			allowed["APPDATA"] = true
			allowed["LOCALAPPDATA"] = true
		}
		for k := range envMap {
			if !allowed[k] {
				t.Errorf("unexpected env var passed to tool: %s", k)
			}
		}
		logged := logBuf.String()
		if !strings.Contains(logged, "[test/happy] hello from stderr\n") || !strings.Contains(logged, "[test/happy] second line\n") {
			t.Fatalf("unexpected stderr log: %q", logged)
		}
	})

	t.Run("pre_start_refusals", func(t *testing.T) {
		tool, _ := newFakeTool(t, binPath, "test/prestart")
		_, err := tool.Call(context.Background(), "not-declared", nil, nil)
		requireAppErrCode(t, err, "unsupported")

		changed := *tool
		changed.ProgramSHA256 = strings.Repeat("0", 64)
		_, err = changed.Call(context.Background(), "echo", nil, nil)
		requireAppErrCode(t, err, "incompatible")

		outside := *tool
		outside.Program = binPath
		_, err = outside.Call(context.Background(), "echo", nil, nil)
		requireAppErrCode(t, err, "incompatible")

		_, err = tool.Call(context.Background(), "secret-leak", map[string]any{}, map[string]string{"key": "short"})
		requireAppErrCode(t, err, "invalid_request")

		_, err = tool.Call(context.Background(), "echo", map[string]any{"big": strings.Repeat("x", 17<<20)}, nil)
		requireAppErrCode(t, err, "invalid_request")

		_, err = tool.Call(context.Background(), "secret-leak", map[string]any{}, nil)
		requireAppErrCode(t, err, "invalid_request")

		_, err = tool.Call(context.Background(), "secret-ref", map[string]any{}, map[string]string{"key": "sk-test-12345678"})
		requireAppErrCode(t, err, "unsupported")
	})

	t.Run("secrets_delivery_and_redaction", func(t *testing.T) {
		tool, logBuf := newFakeTool(t, binPath, "test/secrets")
		secretVal := "sk-test-\"quoted\"\nsecret-999"
		callerIn := map[string]any{"extra": "keep"}
		out, err := tool.Call(context.Background(), "secret-leak", callerIn, map[string]string{"key": secretVal})
		if err != nil {
			t.Fatalf("Call failed: %v", err)
		}
		if _, mutated := callerIn["key"]; mutated {
			t.Fatalf("caller input map was mutated: %v", callerIn)
		}
		if strings.Contains(string(out), secretVal) || strings.Contains(string(out), "quoted") {
			t.Fatalf("secret leaked in output: %s", out)
		}
		var got map[string]any
		if err := json.Unmarshal(out, &got); err != nil {
			t.Fatalf("redacted output is not valid JSON: %v\n%s", err, out)
		}
		if got["ref_start"] != true || got["ref_len"] != float64(34) {
			t.Fatalf("unexpected ref shape: %v", got)
		}
		if got["val_len"] != float64(len(secretVal)) {
			t.Fatalf("program did not receive full secret value: %v", got)
		}
		if got["leaked"] != "prefix [redacted] suffix" {
			t.Fatalf("got leaked=%q, want redacted", got["leaked"])
		}
		if got["[redacted]"] != "secret-key" {
			t.Fatalf("secret key in output object was not redacted: %v", got)
		}
		if strings.Contains(logBuf.String(), "secret-999") {
			t.Fatalf("secret leaked into stderr log: %q", logBuf.String())
		}
	})

	t.Run("program_error_and_redaction", func(t *testing.T) {
		tool, _ := newFakeTool(t, binPath, "test/operr")
		secretVal := "sk-test-err-secret-777"
		_, err := tool.Call(context.Background(), "op-error", nil, map[string]string{"key": secretVal})
		ae := requireAppErrCode(t, err, "invalid_request")
		if strings.Contains(ae.Message, secretVal) || !strings.Contains(ae.Message, "[redacted]") {
			t.Fatalf("error message not redacted: %q", ae.Message)
		}
	})

	t.Run("hello_and_describe_failures", func(t *testing.T) {
		cases := []struct {
			mode    string
			code    string
			startup time.Duration
		}{
			{"hello-not-hello", "extension_crashed", 0},
			{"hello-bad-contract", "incompatible", 0},
			{"hello-bad-version", "incompatible", 0},
			{"hello-null-version", "incompatible", 0},
			{"hello-bad-id", "incompatible", 0},
			{"hello-bad-sha", "incompatible", 0},
			{"hello-timeout", "extension_unavailable", 200 * time.Millisecond},
			{"describe-bad-ops", "incompatible", 0},
			{"describe-bad-state", "incompatible", 0},
			{"describe-error", "incompatible", 0},
		}
		for _, tc := range cases {
			t.Run(tc.mode, func(t *testing.T) {
				tool, _ := newFakeTool(t, binPath, "test/"+tc.mode)
				tool.startupTimeout = tc.startup
				setFakeMode(t, tool, tc.mode)
				_, err := tool.Call(context.Background(), "echo", nil, nil)
				requireAppErrCode(t, err, tc.code)
			})
		}
	})

	t.Run("frame_violations", func(t *testing.T) {
		for _, op := range []string{"oversize-frame", "missing-id", "unknown-type", "invalid-json"} {
			t.Run(op, func(t *testing.T) {
				tool, _ := newFakeTool(t, binPath, "test/"+op)
				_, err := tool.Call(context.Background(), op, nil, nil)
				requireAppErrCode(t, err, "extension_crashed")
			})
		}
	})

	t.Run("host_requests_refused_and_ignored", func(t *testing.T) {
		tool, _ := newFakeTool(t, binPath, "test/hostreqs")
		out, err := tool.Call(context.Background(), "host-requests", nil, nil)
		if err != nil {
			t.Fatalf("Call failed: %v", err)
		}
		var replies map[string]struct {
			Type  string `json:"type"`
			Error struct {
				Code string `json:"code"`
			} `json:"error"`
		}
		if err := json.Unmarshal(out, &replies); err != nil {
			t.Fatalf("unmarshal: %v", err)
		}
		for _, k := range []string{"call", "jobs", "spawn", "runtime", "files", "id_chain", "id_caller", "id_requester", "id_from", "id_origin", "id_context", "bad_for"} {
			r := replies[k]
			if r.Type != "error" || r.Error.Code != "permission" {
				t.Errorf("%s: got %+v, want error permission", k, r)
			}
		}
		if replies["bad_ticket"].Type != "error" || replies["bad_ticket"].Error.Code != "invalid_request" {
			t.Errorf("bad_ticket: got %+v, want invalid_request", replies["bad_ticket"])
		}
	})

	t.Run("cancel_cooperative_and_unresponsive", func(t *testing.T) {
		tool, _ := newFakeTool(t, binPath, "test/cancel-coop")
		ctx := cancelOnceStarted(t, tool)
		_, err := tool.Call(ctx, "cancel-coop", nil, nil)
		requireAppErrCode(t, err, "cancelled")

		hangTool, _ := newFakeTool(t, binPath, "test/cancel-hang")
		hangTool.cancelTimeout = 150 * time.Millisecond
		_, err = hangTool.Call(cancelOnceStarted(t, hangTool), "cancel-hang", nil, nil)
		requireAppErrCode(t, err, "cancelled")

		out, err := hangTool.Call(context.Background(), "echo", nil, nil)
		if err != nil {
			t.Fatalf("follow-up echo failed: %v", err)
		}
		var got struct {
			Unknown []appVaultUnknown `json:"unknown"`
		}
		if err := json.Unmarshal(out, &got); err != nil {
			t.Fatal(err)
		}
		if len(got.Unknown) != 1 || got.Unknown[0].Op != "cancel-hang" || got.Unknown[0].Generation != hangTool.SHA256 {
			t.Fatalf("expected unanswered cancel write op in unknown, got %+v", got.Unknown)
		}
	})

	t.Run("a program that stops reading cannot hold a call past its context", func(t *testing.T) {
		tool, _ := newFakeTool(t, binPath, "test/stop-reading")
		tool.cancelTimeout = 200 * time.Millisecond
		setFakeMode(t, tool, "stop-reading")
		start := time.Now()
		_, err := tool.Call(cancelOnceStarted(t, tool), "echo", map[string]any{"big": strings.Repeat("x", 65500)}, nil)
		requireAppErrCode(t, err, "cancelled")
		if took := time.Since(start); took > 10*time.Second {
			t.Fatalf("the call took %s", took)
		}
	})

	t.Run("crash_unknown_tracking", func(t *testing.T) {
		tool, _ := newFakeTool(t, binPath, "test/crash-unknown")
		_, err := tool.Call(context.Background(), "crash-read", nil, nil)
		requireAppErrCode(t, err, "extension_crashed")

		out, err := tool.Call(context.Background(), "echo", nil, nil)
		if err != nil {
			t.Fatal(err)
		}
		var got struct {
			Unknown []appVaultUnknown `json:"unknown"`
		}
		if err := json.Unmarshal(out, &got); err != nil {
			t.Fatal(err)
		}
		if len(got.Unknown) != 1 || got.Unknown[0].Op != "crash-read" || !isOpaqueID("c", got.Unknown[0].ID) {
			t.Fatalf("read crash unknown = %+v", got.Unknown)
		}
		readCrash := got.Unknown[0].ID

		_, err = tool.Call(context.Background(), "crash-write", nil, nil)
		requireAppErrCode(t, err, "extension_crashed")
		if te := (*AppToolError)(nil); !errors.As(err, &te) || !te.Unknown {
			t.Errorf("a call that crashed is not marked unknown: %#v", err)
		}

		out, err = tool.Call(context.Background(), "echo", nil, nil)
		if err != nil {
			t.Fatal(err)
		}
		if err := json.Unmarshal(out, &got); err != nil {
			t.Fatal(err)
		}
		if len(got.Unknown) != 1 || got.Unknown[0].Op != "crash-write" || got.Unknown[0].Generation != tool.SHA256 || got.Unknown[0].ID == readCrash {
			t.Fatalf("write crash unknown = %+v", got.Unknown)
		}

		out, err = tool.Call(context.Background(), "echo", nil, nil)
		if err != nil {
			t.Fatal(err)
		}
		got.Unknown = nil
		if err := json.Unmarshal(out, &got); err != nil {
			t.Fatal(err)
		}
		if len(got.Unknown) != 0 {
			t.Fatalf("unknown should be cleared after describe succeeds, got %+v", got.Unknown)
		}
	})

	t.Run("vault_secret_refusal", func(t *testing.T) {
		tool, _ := newFakeTool(t, binPath, "test/vault-secret")
		out, err := tool.Call(context.Background(), "secret-vault-leak", nil, map[string]string{"key": "sk-test-vault-secret-42"})
		if err != nil {
			t.Fatal(err)
		}
		var replies map[string]struct {
			Type  string `json:"type"`
			Error struct {
				Code string `json:"code"`
			} `json:"error"`
		}
		if err := json.Unmarshal(out, &replies); err != nil {
			t.Fatal(err)
		}
		for _, k := range []string{"label_val", "label_ref", "intent_val", "intent_ref"} {
			if replies[k].Type != "error" || replies[k].Error.Code != "invalid_request" {
				t.Errorf("%s: got %+v, want invalid_request", k, replies[k])
			}
		}
	})

	t.Run("vault_backups_and_journals", func(t *testing.T) {
		tool, _ := newFakeTool(t, binPath, "test/vault-ops")
		callVaultSteps := func(steps ...map[string]any) []map[string]any {
			t.Helper()
			raw, err := tool.Call(context.Background(), "vault-ops", map[string]any{"steps": steps}, nil)
			if err != nil {
				t.Fatalf("vault-ops call failed: %v", err)
			}
			var list []map[string]any
			if err := json.Unmarshal(raw, &list); err != nil {
				t.Fatal(err)
			}
			return list
		}
		callVault := func(action string, req map[string]any) map[string]any {
			t.Helper()
			return callVaultSteps(map[string]any{"action": action, "req": req})[0]
		}
		assertErr := func(m map[string]any, code string) {
			t.Helper()
			if m["type"] != "error" {
				t.Fatalf("expected error %q, got %v", code, m)
			}
			e, _ := m["error"].(map[string]any)
			if e["code"] != code {
				t.Fatalf("got error code %v (%v), want %q", e["code"], e["message"], code)
			}
		}

		payload := base64.StdEncoding.EncodeToString([]byte("hello backup"))
		put := callVault("backup.put", map[string]any{"label": "first", "data": payload})
		if put["type"] != "result" {
			t.Fatalf("backup.put failed: %v", put)
		}
		bid := put["output"].(map[string]any)["backup"].(string)
		if !isOpaqueID("b", bid) {
			t.Fatalf("bad backup id %q", bid)
		}

		if err := os.WriteFile(filepath.Join(tool.Data, "vault", "stray-orphan"), []byte("junk"), 0o600); err != nil {
			t.Fatal(err)
		}
		got := callVault("backup.get", map[string]any{"backup": bid})
		if got["type"] != "result" || got["output"].(map[string]any)["data"] != payload {
			t.Fatalf("backup.get mismatch: %v", got)
		}
		if _, err := os.Stat(filepath.Join(tool.Data, "vault", "stray-orphan")); !os.IsNotExist(err) {
			t.Fatalf("orphan file was not swept")
		}

		list := callVault("backup.list", map[string]any{})
		if len(list["output"].(map[string]any)["backups"].([]any)) != 1 {
			t.Fatalf("backup.list mismatch: %v", list)
		}

		assertErr(callVault("backup.put", map[string]any{"label": strings.Repeat("a", 65), "data": ""}), "invalid_request")
		assertErr(callVault("backup.put", map[string]any{"label": "bad\nline", "data": ""}), "invalid_request")
		assertErr(callVault("backup.put", map[string]any{"label": "bad-b64", "data": "not*base64"}), "invalid_request")
		assertErr(callVault("backup.get", map[string]any{"backup": "not-an-id"}), "invalid_request")
		assertErr(callVault("backup.get", map[string]any{"backup": "b-" + strings.Repeat("0", 32)}), "not_found")
		assertErr(callVault("backup.delete", map[string]any{"backup": "b-" + strings.Repeat("0", 32)}), "not_found")
		assertErr(callVault("unknown.op", map[string]any{}), "unsupported")

		del := callVault("backup.delete", map[string]any{"backup": bid})
		if del["type"] != "result" {
			t.Fatalf("backup.delete failed: %v", del)
		}
		assertErr(callVault("backup.get", map[string]any{"backup": bid}), "not_found")

		assertErr(callVault("journal.begin", map[string]any{"intent": "not-an-object"}), "invalid_request")
		assertErr(callVault("journal.begin", map[string]any{"intent": map[string]any{"big": strings.Repeat("a", 17<<10)}}), "invalid_request")

		jSteps := callVaultSteps(
			map[string]any{"action": "journal.begin", "req": map[string]any{"intent": map[string]any{"op": "apply"}}},
			map[string]any{"action": "journal.begin", "req": map[string]any{"intent": map[string]any{}}},
			map[string]any{"action": "journal.end", "req": map[string]any{"journal": "$LAST_JOURNAL", "outcome": "bogus"}},
			map[string]any{"action": "journal.commit", "req": map[string]any{"journal": "$LAST_JOURNAL"}},
			map[string]any{"action": "journal.commit", "req": map[string]any{"journal": "$LAST_JOURNAL"}},
			map[string]any{"action": "journal.end", "req": map[string]any{"journal": "$LAST_JOURNAL", "outcome": "rolled_back"}},
		)
		jb := jSteps[0]
		if jb["type"] != "result" {
			t.Fatalf("journal.begin failed: %v", jb)
		}
		jid := jb["output"].(map[string]any)["journal"].(string)
		if !isOpaqueID("j", jid) {
			t.Fatalf("bad journal id %q", jid)
		}
		assertErr(jSteps[1], "unavailable")
		assertErr(jSteps[2], "invalid_request")
		jc := jSteps[3]
		if jc["type"] != "result" || jc["output"].(map[string]any)["outcome"] != "committed" {
			t.Fatalf("journal.commit failed: %v", jc)
		}
		jcAgain := jSteps[4]
		if jcAgain["type"] != "result" || jcAgain["output"].(map[string]any)["again"] != true {
			t.Fatalf("idempotent commit failed: %v", jcAgain)
		}
		assertErr(jSteps[5], "invalid_request")
	})

	t.Run("vault_limits_direct", func(t *testing.T) {
		v := newAppVault("test/limits", filepath.Join(t.TempDir(), "vault"), "gen1", nil, nil)
		tooBig := base64.StdEncoding.EncodeToString(make([]byte, appVaultMaxImage+1))
		_, aerr := v.handle("op", false, nil, map[string]json.RawMessage{
			"op":    json.RawMessage(`"backup.put"`),
			"label": json.RawMessage(`"big"`),
			"data":  json.RawMessage(`"` + tooBig + `"`),
		})
		if aerr == nil || aerr.Code != "invalid_request" {
			t.Fatalf("expected invalid_request for >512KiB backup, got %v", aerr)
		}
		for i := range appVaultMaxBackups {
			_, aerr := v.handle("op", false, nil, map[string]json.RawMessage{
				"op":    json.RawMessage(`"backup.put"`),
				"label": json.RawMessage(fmt.Sprintf(`"b-%d"`, i)),
				"data":  json.RawMessage(`""`),
			})
			if aerr != nil {
				t.Fatalf("backup %d failed: %v", i, aerr)
			}
		}
		_, aerr = v.handle("op", false, nil, map[string]json.RawMessage{
			"op":    json.RawMessage(`"backup.put"`),
			"label": json.RawMessage(`"overflow"`),
			"data":  json.RawMessage(`""`),
		})
		if aerr == nil || aerr.Code != "unavailable" {
			t.Fatalf("expected unavailable at 257th backup, got %v", aerr)
		}

		for i := range appVaultKeepEnded + 5 {
			res, aerr := v.handle("op", false, nil, map[string]json.RawMessage{
				"op":     json.RawMessage(`"journal.begin"`),
				"intent": json.RawMessage(fmt.Sprintf(`{"n":%d}`, i)),
			})
			if aerr != nil {
				t.Fatalf("journal.begin %d: %v", i, aerr)
			}
			jid := res.(map[string]any)["journal"].(string)
			_, aerr = v.handle("op", false, nil, map[string]json.RawMessage{
				"op":      json.RawMessage(`"journal.commit"`),
				"journal": json.RawMessage(`"` + jid + `"`),
			})
			if aerr != nil {
				t.Fatalf("journal.commit %d: %v", i, aerr)
			}
		}
		root, idx, err := v.load(false)
		if err != nil {
			t.Fatal(err)
		}
		root.Close()
		if len(idx.Journals) != appVaultKeepEnded {
			t.Fatalf("kept %d ended journals, want %d", len(idx.Journals), appVaultKeepEnded)
		}
	})

	t.Run("describe_journal_reconciliation", func(t *testing.T) {
		tool, _ := newFakeTool(t, binPath, "test/reconcile")
		_, err := tool.Call(context.Background(), "crash-with-journal", nil, nil)
		requireAppErrCode(t, err, "extension_crashed")

		setFakeMode(t, tool, "describe-no-reconcile")
		_, err = tool.Call(context.Background(), "echo", nil, nil)
		requireAppErrCode(t, err, "extension_protocol")

		setFakeMode(t, tool, "")
		out, err := tool.Call(context.Background(), "echo", nil, nil)
		if err != nil {
			t.Fatalf("reconcile echo failed: %v", err)
		}
		var got struct {
			Journals       []map[string]any `json:"journals"`
			DescribeChecks map[string]struct {
				Type  string `json:"type"`
				Error struct {
					Code string `json:"code"`
				} `json:"error"`
			} `json:"describe_checks"`
		}
		if err := json.Unmarshal(out, &got); err != nil {
			t.Fatal(err)
		}
		if len(got.Journals) != 1 {
			t.Fatalf("expected 1 open journal in describe, got %v", got.Journals)
		}
		for _, k := range []string{"put_refused", "delete_refused", "begin_refused"} {
			c := got.DescribeChecks[k]
			if c.Type != "error" || c.Error.Code != "permission" {
				t.Errorf("%s: got %+v, want permission", k, c)
			}
		}
		if c := got.DescribeChecks["other_end_refused"]; c.Type != "error" || c.Error.Code != "not_found" {
			t.Errorf("other_end_refused: got %+v, want not_found", c)
		}
		if got.DescribeChecks["list_ok"].Type != "result" || got.DescribeChecks["end_ok"].Type != "result" {
			t.Errorf("describe allowed ops failed: %+v", got.DescribeChecks)
		}
	})

	t.Run("concurrent_calls_serialized", func(t *testing.T) {
		tool, _ := newFakeTool(t, binPath, "test/serialized")
		var wg sync.WaitGroup
		errs := make([]error, 2)
		for i := range 2 {
			wg.Add(1)
			go func(idx int) {
				defer wg.Done()
				_, errs[idx] = tool.Call(context.Background(), "serialize-check", nil, nil)
			}(i)
		}
		wg.Wait()
		for i, err := range errs {
			if err != nil {
				t.Fatalf("call %d failed: %v", i, err)
			}
		}
	})

	t.Run("manifest_secrets_validation", func(t *testing.T) {
		base := func(sec string) []byte {
			return []byte(fmt.Sprintf(`{
				"manifest_version": 1,
				"id": "test/pkg",
				"version": "0.1.0",
				"protocol": [0],
				"programs": {"linux/amd64": "bin/p"},
				"app": {
					"version": 0,
					"tier": "native",
					"host_versions": [0],
					"programs": {"linux/amd64": "bin/a"},
					"operations": [{
						"id": "apply",
						"description": "apply",
						"secrets": %s,
						"input_schema": {"type": "object"},
						"output_schema": {"type": "object"}
					}],
					"state": {"version": 0, "readable_versions": [0]}
				}
			}`, sec))
		}
		if _, err := ParseManifest(base(`{"key":"value","tok":"reference"}`), t.TempDir()); err != nil {
			t.Fatalf("valid secrets rejected: %v", err)
		}
		if _, err := ParseManifest(base(`{"key":"bogus"}`), t.TempDir()); err == nil {
			t.Fatalf("invalid secret kind accepted")
		}
	})
}

func TestAppToolRealPrograms(t *testing.T) {
	if _, err := exec.LookPath("cargo"); err != nil {
		t.Skip("cargo not on PATH")
	}
	wd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	codingToolsDir := filepath.Clean(filepath.Join(wd, "..", "..", "coding-tools"))
	if _, err := os.Stat(filepath.Join(codingToolsDir, "Cargo.toml")); err != nil {
		t.Fatalf("coding-tools Cargo.toml not found at %s: %v", codingToolsDir, err)
	}
	targetDir := filepath.Join(codingToolsDir, "target")
	profile := testenv.AddonProfile()
	buildCmd := exec.Command("cargo", "build", "--profile", profile, "--locked", "-p", "codex-setup", "-p", "claude-code")
	buildCmd.Dir = codingToolsDir
	buildCmd.Env = append(os.Environ(), "CARGO_TARGET_DIR="+targetDir)
	if out, err := buildCmd.CombinedOutput(); err != nil {
		t.Fatalf("cargo build failed: %v\n%s", err, out)
	}

	platform := runtime.GOOS + "/" + runtime.GOARCH
	exeSuffix := ""
	if runtime.GOOS == "windows" {
		exeSuffix = ".exe"
	}

	loadRealTool := func(t *testing.T, crateDir, binName string) (*AppTool, string) {
		t.Helper()
		pkgDir := t.TempDir()
		manifestSrc := filepath.Join(codingToolsDir, crateDir, ManifestFile)
		manifestBytes, err := os.ReadFile(manifestSrc)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(pkgDir, ManifestFile), manifestBytes, 0o600); err != nil {
			t.Fatal(err)
		}
		var parsed struct {
			ID  string          `json:"id"`
			App AppContribution `json:"app"`
		}
		if err := json.Unmarshal(manifestBytes, &parsed); err != nil {
			t.Fatal(err)
		}
		relProg, ok := parsed.App.Programs[platform]
		if !ok {
			t.Skipf("%s has no program for %s", parsed.ID, platform)
		}
		dstProg := filepath.Join(pkgDir, filepath.FromSlash(relProg))
		if err := os.MkdirAll(filepath.Dir(dstProg), 0o700); err != nil {
			t.Fatal(err)
		}
		srcProg := filepath.Join(targetDir, profile, binName+exeSuffix)
		progBytes, err := os.ReadFile(srcProg)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(dstProg, progBytes, 0o700); err != nil {
			t.Fatal(err)
		}
		sum := sha256.Sum256(progBytes)
		homeDir := t.TempDir()
		return &AppTool{
			ID:            parsed.ID,
			Dir:           pkgDir,
			Program:       dstProg,
			SHA256:        hex.EncodeToString(sum[:]),
			ProgramSHA256: hex.EncodeToString(sum[:]),
			App:           parsed.App,
			Home:          homeDir,
			Folders:       []string{},
			Data:          t.TempDir(),
			Log:           io.Discard,
		}, homeDir
	}

	t.Setenv(toolenv.CodexHome, t.TempDir())
	t.Setenv(toolenv.ClaudeConfigDir, t.TempDir())

	t.Run("codex-setup", func(t *testing.T) {
		tool, homeDir := loadRealTool(t, "codex", "codex-setup")
		if err := os.MkdirAll(filepath.Join(homeDir, ".codex"), 0o700); err != nil {
			t.Fatal(err)
		}
		baseURL := "http://127.0.0.1:41999"
		key := "sk-test-codex-real-123456"

		prevRaw, err := tool.Call(context.Background(), "preview", map[string]any{"base_url": baseURL}, nil)
		if err != nil {
			t.Fatalf("codex preview: %v", err)
		}
		var prev struct {
			Targets []any `json:"targets"`
		}
		if err := json.Unmarshal(prevRaw, &prev); err != nil {
			t.Fatal(err)
		}
		if len(prev.Targets) != 3 {
			t.Fatalf("expected 3 targets from codex preview, got %s", prevRaw)
		}

		impRaw, err := tool.Call(context.Background(), "import", map[string]any{
			"models": []map[string]any{
				{"slug": "gpt-6.1-sol"},
				{"slug": "gpt-6-astra"},
			},
		}, nil)
		if err != nil {
			t.Fatalf("codex import: %v", err)
		}
		var imp struct {
			Models []any `json:"models"`
		}
		if err := json.Unmarshal(impRaw, &imp); err != nil {
			t.Fatal(err)
		}
		if len(imp.Models) != 2 {
			t.Fatalf("expected 2 imported models, got %s", impRaw)
		}

		applyIn := map[string]any{
			"targets":        prev.Targets,
			"base_url":       baseURL,
			"model":          "gpt-6.1-sol",
			"approval_model": "",
			"agents": map[string]any{
				"enabled":     true,
				"max_threads": nil,
				"model":       "",
				"effort":      "",
				"interrupt":   true,
			},
			"models": imp.Models,
		}
		applyRaw, err := tool.Call(context.Background(), "apply", applyIn, map[string]string{"key": key})
		if err != nil {
			t.Fatalf("codex apply: %v", err)
		}
		if strings.Contains(string(applyRaw), key) {
			t.Fatalf("key leaked in codex apply reply: %s", applyRaw)
		}

		cfgPath := filepath.Join(homeDir, ".codex", "config.toml")
		cfgBytes, err := os.ReadFile(cfgPath)
		if err != nil {
			t.Fatalf("reading config.toml: %v", err)
		}
		cfg := string(cfgBytes)
		if !strings.Contains(cfg, `openai_base_url = "`+baseURL+`/v1"`) || strings.Contains(cfg, key) {
			t.Fatalf("config.toml missing expected settings:\n%s", cfg)
		}
		signBytes, err := os.ReadFile(filepath.Join(homeDir, ".codex", "auth.json"))
		if err != nil || !strings.Contains(string(signBytes), key) {
			t.Fatalf("auth.json does not hold the key: %v\n%s", err, signBytes)
		}

		prev2Raw, err := tool.Call(context.Background(), "preview", map[string]any{"base_url": baseURL}, nil)
		if err != nil {
			t.Fatalf("codex preview after apply: %v", err)
		}
		var prev2 struct {
			Targets []any `json:"targets"`
			Applied bool  `json:"applied"`
		}
		if err := json.Unmarshal(prev2Raw, &prev2); err != nil {
			t.Fatal(err)
		}
		if !prev2.Applied {
			t.Fatalf("expected applied=true after apply, got %s", prev2Raw)
		}
		if _, err := tool.Call(context.Background(), "clear", map[string]any{"targets": prev2.Targets}, nil); err != nil {
			t.Fatalf("codex clear: %v", err)
		}
		if _, err := os.Stat(cfgPath); !os.IsNotExist(err) {
			t.Fatalf("expected config.toml removed after clear, stat err=%v", err)
		}
	})

	t.Run("claude-code", func(t *testing.T) {
		tool, homeDir := loadRealTool(t, "claude-code", "claude-code")
		baseURL := "http://127.0.0.1:41999"
		key := "sk-test-claude-real-123456"

		prevRaw, err := tool.Call(context.Background(), "preview", map[string]any{"base_url": baseURL}, nil)
		if err != nil {
			t.Fatalf("claude-code preview: %v", err)
		}
		var prev struct {
			Targets      []any  `json:"targets"`
			CreateFolder string `json:"create_folder"`
		}
		if err := json.Unmarshal(prevRaw, &prev); err != nil {
			t.Fatal(err)
		}
		if len(prev.Targets) != 1 {
			t.Fatalf("expected 1 target from claude-code preview, got %s", prevRaw)
		}

		applyIn := map[string]any{
			"targets":              prev.Targets,
			"base_url":             baseURL,
			"opus":                 "claude-opus-5-5",
			"opus_1m":              false,
			"sonnet":               "claude-sonnet-5-5",
			"sonnet_1m":            false,
			"haiku":                "claude-haiku-5-5",
			"haiku_1m":             false,
			"fable":                "",
			"fable_1m":             false,
			"startup_model":        "opus",
			"subagent_model":       "",
			"max_context_tokens":   200000,
			"auto_compact_pct":     90,
			"disable_auto_compact": false,
		}
		if prev.CreateFolder != "" {
			applyIn["create_folder"] = prev.CreateFolder
		}
		applyRaw, err := tool.Call(context.Background(), "apply", applyIn, map[string]string{"key": key})
		if err != nil {
			t.Fatalf("claude-code apply: %v", err)
		}
		if strings.Contains(string(applyRaw), key) {
			t.Fatalf("key leaked in claude-code apply reply: %s", applyRaw)
		}

		settingsPath := filepath.Join(homeDir, ".claude", "settings.json")
		settingsBytes, err := os.ReadFile(settingsPath)
		if err != nil {
			t.Fatalf("reading settings.json: %v", err)
		}
		var settings struct {
			Env map[string]string `json:"env"`
		}
		if err := json.Unmarshal(settingsBytes, &settings); err != nil {
			t.Fatalf("parsing settings.json: %v\n%s", err, settingsBytes)
		}
		if settings.Env["ANTHROPIC_BASE_URL"] != baseURL || settings.Env["ANTHROPIC_AUTH_TOKEN"] != key {
			t.Fatalf("settings.json missing expected env: %+v", settings.Env)
		}

		prev2Raw, err := tool.Call(context.Background(), "preview", map[string]any{"base_url": baseURL}, nil)
		if err != nil {
			t.Fatalf("claude-code preview after apply: %v", err)
		}
		var prev2 struct {
			Targets []any `json:"targets"`
			Applied bool  `json:"applied"`
		}
		if err := json.Unmarshal(prev2Raw, &prev2); err != nil {
			t.Fatal(err)
		}
		if !prev2.Applied {
			t.Fatalf("expected applied=true after apply, got %s", prev2Raw)
		}
		if _, err := tool.Call(context.Background(), "clear", map[string]any{"targets": prev2.Targets}, nil); err != nil {
			t.Fatalf("claude-code clear: %v", err)
		}
		if b, err := os.ReadFile(settingsPath); err == nil {
			if strings.Contains(string(b), key) || strings.Contains(string(b), baseURL) {
				t.Fatalf("settings.json still contains applied values after clear:\n%s", b)
			}
		} else if !os.IsNotExist(err) {
			t.Fatalf("reading settings.json after clear: %v", err)
		}
	})
}
