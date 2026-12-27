package core

import (
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/stdotwork/pluxy/internal/host"
	"github.com/stdotwork/pluxy/internal/testenv"
	"github.com/stdotwork/pluxy/management"
)

const (
	stoppableAddonProgram = "CORETEST_ADDON_PROGRAM"
	stoppableAddonStop    = "CORETEST_ADDON_STOP"
	editMeanwhile         = "\n[tui]\nnotifications = true\n"
)

func serveStoppableAddon(program string) {
	stop := os.Getenv(stoppableAddonStop)
	cmd := exec.Command(program)
	cmd.Stderr = os.Stderr
	in, inErr := cmd.StdinPipe()
	out, outErr := cmd.StdoutPipe()
	if err := errors.Join(inErr, outErr, cmd.Start()); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	go func() {
		_, _ = io.Copy(in, os.Stdin)
		in.Close()
	}()
	state := filepath.Join(os.Getenv("PLUXY_TOOL_DATA_DIR"), "transactions.json")
	var before []byte
	for {
		var head [4]byte
		if _, err := io.ReadFull(out, head[:]); err != nil {
			break
		}
		body := make([]byte, binary.BigEndian.Uint32(head[:]))
		if _, err := io.ReadFull(out, body); err != nil {
			break
		}
		var frame struct {
			Type, Op string
			Output   map[string]any
		}
		_ = json.Unmarshal(body, &frame)
		pi, _ := frame.Output["pi"].(map[string]any)
		migrate := pi != nil && frame.Output["applied"] == true && os.Rename(stop, stop+".preview") == nil
		warn := frame.Output["adapter"] != nil && frame.Output["outcome"] != nil && os.Remove(stop+".warning") == nil
		if migrate || warn {
			if migrate {
				pi["migrate"] = true
			} else {
				frame.Output["outcome"] = "applied"
				frame.Output["warning"] = "sensitive cleanup detail"
			}
			var result map[string]json.RawMessage
			_ = json.Unmarshal(body, &result)
			result["output"], _ = json.Marshal(frame.Output)
			body, _ = json.Marshal(result)
			binary.BigEndian.PutUint32(head[:], uint32(len(body)))
			for deadline := time.Now().Add(20 * time.Second); migrate && time.Now().Before(deadline); time.Sleep(time.Millisecond) {
				if _, err := os.Stat(stop + ".preview"); os.IsNotExist(err) {
					break
				}
			}
		}
		if frame.Type == "vault" && frame.Op == "journal.begin" {
			before, _ = os.ReadFile(state)
		}
		if edited, err := os.ReadFile(stop); err == nil && frame.Type == "vault" && frame.Op == "journal.commit" {
			_ = cmd.Process.Kill()
			_ = cmd.Wait()
			if err := errors.Join(os.Remove(stop), putBackState(state, before), appendTo(string(edited), editMeanwhile)); err != nil {
				fmt.Fprintln(os.Stderr, err)
			}
			os.Exit(1)
		}
		_, _ = os.Stdout.Write(append(head[:], body...))
	}
	if cmd.Wait() != nil {
		os.Exit(1)
	}
	os.Exit(0)
}

func putBackState(path string, before []byte) error {
	if before == nil {
		return os.Remove(path)
	}
	return os.WriteFile(path, before, 0o600)
}

func appendTo(path, text string) error {
	b, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	return os.WriteFile(path, append(b, text...), 0o600)
}

func installStoppableAddon(t *testing.T, h http.Handler, crate, name string) string {
	t.Helper()
	program := filepath.Join(clientToolPrograms(t), testenv.Exe(name))
	manifest, err := os.ReadFile(filepath.Join("..", "..", "coding-tools", crate, host.ManifestFile))
	if err != nil {
		t.Fatal(err)
	}
	dir := testenv.Dir(t)
	writeTestFile(t, filepath.Join(dir, host.ManifestFile), string(manifest))
	bin := filepath.Join(dir, "bin")
	if err := os.Mkdir(bin, 0o700); err != nil {
		t.Fatal(err)
	}
	stop := filepath.Join(t.TempDir(), "stop")
	testenv.Program(t, bin, name, stoppableAddonProgram+"="+program, stoppableAddonStop+"="+stop)
	body, _ := json.Marshal(map[string]any{
		"source":           map[string]string{"kind": "folder", "path": dir},
		"allow_unverified": true,
		"enable":           true,
	})
	if rec := manageCall(t, h, http.MethodPost, "/packages", string(body)); rec.Code != http.StatusOK && rec.Code != http.StatusCreated {
		t.Fatalf("installing the add-on = %d %s", rec.Code, rec.Body)
	}
	return stop
}

func listedClient(t *testing.T, h http.Handler, id string) management.SetupClient {
	t.Helper()
	var s management.Setup
	if err := json.Unmarshal(manageCall(t, h, http.MethodGet, "/setup", "").Body.Bytes(), &s); err != nil {
		t.Fatal(err)
	}
	i := slices.IndexFunc(s.Found.Clients, func(c management.SetupClient) bool { return c.ID == id })
	if i < 0 {
		t.Fatalf("GET /setup lists no %s: %+v", id, s.Found.Clients)
	}
	return s.Found.Clients[i]
}

func TestDisconnectAfterAConnectStoppedPartwayTakesItsSettingsOut(t *testing.T) {
	home := connectHome(t)
	h, _ := startManagementCore(t, servingCore)
	stop := installStoppableAddon(t, h, "codex", "codex-setup")
	config, sign := filepath.Join(home, ".codex", "config.toml"), filepath.Join(home, ".codex", "auth.json")
	catalog := filepath.Join(home, ".codex", "pluxy-model-catalog.json")
	mine := "model = \"o3\"\napproval_policy = \"on-request\"\n"
	writeTestFile(t, config, mine)
	writeTestFile(t, sign, chatGPTSignIn)

	if now := setupClientNamed(t, h, "codex"); now.State != stateNotConfigured || now.SettingsLeft {
		t.Fatalf("GET /setup before the connect lists %+v, want it not connected", now)
	}

	writeTestFile(t, stop, config)
	rec := manageCall(t, h, http.MethodPost, "/setup/clients/codex/connect", `{"agent_tools":false}`)
	if rec.Code != http.StatusServiceUnavailable && rec.Code != http.StatusBadGateway {
		t.Fatalf("connect with the add-on stopped partway = %d %s", rec.Code, rec.Body)
	}
	if b, _ := os.ReadFile(config); !strings.Contains(string(b), "openai_base_url") || !strings.Contains(string(b), "model_catalog_json") || !strings.HasSuffix(string(b), editMeanwhile) {
		t.Fatalf("config after the stop, want pluxy's settings and the edit:\n%s", b)
	}

	if now := listedClient(t, h, "codex"); now.State != stateNotConfigured || !now.SettingsLeft || !now.ConnectedByPluxy {
		t.Errorf("GET /setup after the stop lists %+v, want it not connected, with pluxy's settings left", now)
	}

	code, off, body := connectCall(t, h, "disconnect", "codex")
	if off.Client.State != stateNotConfigured || off.Client.SettingsLeft {
		t.Errorf("the tool after disconnect = %+v, want nothing left", off.Client)
	}
	if code != http.StatusOK || len(off.Files) != 3 || off.Files[0].Change != management.ClientFileMerged || !off.KeyRemoved {
		t.Errorf("disconnect = %d %s, want config.toml merged and the client key removed", code, body)
	}
	if b, _ := os.ReadFile(config); string(b) != mine+editMeanwhile {
		t.Errorf("config after disconnect:\n%s", b)
	}
	if b, _ := os.ReadFile(sign); string(b) != chatGPTSignIn {
		t.Errorf("auth.json after disconnect:\n%s", b)
	}
	if _, err := os.Stat(catalog); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("the model catalog is still there: %v", err)
	}
	if code, _, body := connectCall(t, h, "disconnect", "codex"); code != http.StatusConflict || !strings.Contains(body, "pluxy has nothing to undo for Codex") {
		t.Errorf("disconnect again = %d %s", code, body)
	}

	if code, _, body := connectCall(t, h, "connect", "codex"); code != http.StatusOK {
		t.Fatalf("connect afterwards = %d %s", code, body)
	}
	if code, _, body := connectCall(t, h, "disconnect", "codex"); code != http.StatusOK {
		t.Fatalf("disconnect afterwards = %d %s", code, body)
	}
	if b, _ := os.ReadFile(config); string(b) != mine+editMeanwhile {
		t.Errorf("config after connecting and disconnecting again:\n%s", b)
	}
}
