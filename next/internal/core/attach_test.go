package core

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/stdotwork/pluxy/next/internal/extconfig"
	"github.com/stdotwork/pluxy/next/llm"
	"github.com/stdotwork/pluxy/next/protocol"
	"github.com/stdotwork/pluxy/next/sdk"
)

const settingsFakeID = "coretest/settings"

func serveSettingsFake() {
	fmt.Fprintf(os.Stderr, "%s started\n", os.Getenv(protocol.EnvExtensionID))
	if f, err := os.OpenFile("starts.log", os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644); err == nil {
		fmt.Fprintf(f, "%d\n", os.Getpid())
		f.Close()
	}
	if _, err := os.Stat("fail-to-start"); err == nil {
		os.Exit(2)
	}
	err := sdk.Serve(sdk.Extension{ID: os.Getenv(protocol.EnvExtensionID), Version: "0.0.0",
		Generate: func(ctx context.Context, call sdk.Call, out *sdk.Stream) error {
			if call.Request.Model == holdModel {
				<-ctx.Done()
				return ctx.Err()
			}
			if _, err := os.Stat("crash-on-call"); err == nil {
				os.Exit(3)
			}
			if err := out.Start(llm.ResponseInfo{ID: "r", Model: call.Request.Model}); err != nil {
				return err
			}
			return out.Finish(llm.Finish{Reason: llm.FinishStop}, nil)
		},
		Configure: func(_ context.Context, settings json.RawMessage) error {
			f, err := os.OpenFile("settings.log", os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
			if err != nil {
				return err
			}
			defer f.Close()
			_, err = fmt.Fprintf(f, "%d %s\n", os.Getpid(), settings)
			return err
		},
		Pieces: map[string]sdk.PieceHandler{silentPiece: func(ctx context.Context, _ *sdk.PieceCall) (protocol.PieceData, error) {
			<-ctx.Done()
			return nil, ctx.Err()
		}},
		Attached: func(ctx context.Context, h *sdk.Host) {
			if os.Getenv(protocol.EnvExtensionID) != notifierPackage {
				return
			}
			accounts, err := h.Accounts(ctx, "")
			if err != nil {
				fmt.Fprintln(os.Stderr, err)
				return
			}
			if _, err := h.Notify(ctx, protocol.Notify{Title: "Started", Body: fmt.Sprintf("%d accounts", len(accounts))}); err != nil {
				fmt.Fprintln(os.Stderr, err)
			}
		},
	})
	if err != nil {
		os.Exit(1)
	}
	os.Exit(0)
}

func writeSettingsFake(t *testing.T, dir, version string) {
	t.Helper()
	m, _ := json.Marshal(map[string]any{
		"manifest_version": 0, "id": settingsFakeID, "version": version, "protocol": []int{protocol.Version},
		"programs": map[string]string{runtime.GOOS + "/" + runtime.GOARCH: "ext"},
		"config": map[string]any{"version": 0, "schema": map[string]any{"type": "object", "properties": map[string]any{
			"greeting": map[string]any{"type": "string", "default": "hello"},
		}}},
	})
	if err := os.WriteFile(filepath.Join(dir, "pluxy-extension.json"), m, 0o644); err != nil {
		t.Fatal(err)
	}
}

func settingsLog(t *testing.T, dir string) []string {
	t.Helper()
	b, _ := os.ReadFile(filepath.Join(dir, "settings.log"))
	return strings.Split(strings.TrimRight(string(b), "\n"), "\n")
}

func TestSnapshotSwapWaitsForASettingsChangeThatReadTheOldOne(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the fake extension is this test binary behind a symlink")
	}
	dir := t.TempDir()
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(self, filepath.Join(dir, "ext")); err != nil {
		t.Fatal(err)
	}
	writeSettingsFake(t, dir, "0.0.1")
	cfg, _ := json.Marshal(map[string]any{
		"listen": "127.0.0.1:0", "client_keys": []string{"fake-client-key-1"}, "management_key": "mgmt-key",
		"packages":  map[string]any{"dir": filepath.Join(t.TempDir(), "packages")},
		"extension": map[string]any{"manifest": filepath.Join(dir, "pluxy-extension.json")},
	})
	path := filepath.Join(t.TempDir(), "config.json")
	if err := os.WriteFile(path, cfg, 0o600); err != nil {
		t.Fatal(err)
	}
	c, err := Start(Options{ConfigPath: path})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(c.Stop)
	old := c.cur.Load().exts[settingsFakeID]
	if old == nil {
		t.Fatal("the fake extension is not prepared")
	}

	read, release, swapped := make(chan struct{}), make(chan struct{}), make(chan struct{}, 1)
	c.settingsRead = func() {
		close(read)
		<-release
	}
	c.swapped = func() {
		select {
		case swapped <- struct{}{}:
		default:
		}
	}
	changed := make(chan error, 1)
	go func() {
		_, err := c.ChangeSettings(settingsFakeID, extconfig.Values{"greeting": json.RawMessage(`"late"`)})
		changed <- err
	}()
	<-read
	writeSettingsFake(t, dir, "0.0.2")
	reloaded := make(chan error, 1)
	go func() { reloaded <- c.Reload("test") }()
	select {
	case <-swapped:
		t.Error("core swapped to the new generation while a settings change that read the old snapshot had not configured it yet")
	case <-time.After(500 * time.Millisecond):
	}
	close(release)
	if err := <-changed; err != nil {
		t.Fatal(err)
	}
	if err := <-reloaded; err != nil {
		t.Fatal(err)
	}
	cur := c.cur.Load().exts[settingsFakeID]
	if cur == old || cur == nil {
		t.Fatal("the reload did not start a new generation")
	}
	s := cur.Generate(context.Background(), protocol.Account{ID: "a"}, llm.Request{Model: "m"})
	newPID := strconv.Itoa(cur.Status().PID)
	for !s.Next().Terminal() {
	}
	s.Close()
	for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		lines := settingsLog(t, dir)
		var last string
		for _, l := range lines {
			if strings.HasPrefix(l, newPID+" ") {
				last = l
			}
		}
		if last == newPID+` {"greeting":"late"}` {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("settings.log %q; want the new program (pid %s) to end on the change", lines, newPID)
		}
	}
}
